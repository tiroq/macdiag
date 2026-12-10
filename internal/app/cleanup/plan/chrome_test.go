package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

type chromePlanFixture struct {
	home    string
	root    string
	cache   string
	entries []string
	kept    []string
	store   Store
	report  native.ChromeReport
	plan    Plan
	now     time.Time
}

func newChromePlanFixture(t *testing.T) *chromePlanFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve home: %v", err)
	}
	f := &chromePlanFixture{home: home, root: home, store: Store{Dir: filepath.Join(home, "plans")}}
	f.cache = filepath.Join(home, "Library", "Caches", "Google", "Chrome")
	for _, dir := range []string{
		"Default/Cache/Cache_Data",
		"Default/Code Cache/js",
		"Default/Storage/ext",
	} {
		if err := os.MkdirAll(filepath.Join(f.cache, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.entries = []string{
		filepath.Join(f.cache, "Default", "Cache", "Cache_Data", "0123456789abcdef_0"),
		filepath.Join(f.cache, "Default", "Cache", "Cache_Data", "0123456789abcdef_1"),
		filepath.Join(f.cache, "Default", "Code Cache", "js", "0011223344556677_0"),
	}
	for _, path := range f.entries {
		if err := os.WriteFile(path, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.kept = []string{
		filepath.Join(f.cache, "Default", "Cache", "Cache_Data", "index"),
		filepath.Join(f.cache, "Default", "Storage", "ext", "state"),
	}
	for _, path := range f.kept {
		if err := os.WriteFile(path, make([]byte, 128), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.report = native.NewChromeAdapter(native.ChromeOptions{
		Home:      home,
		Processes: func(context.Context) ([]native.ChromeProcess, error) { return nil, nil },
		Now:       func() time.Time { return time.Unix(1700000000, 0) },
	}).Scan(context.Background())
	if f.report.State != native.StateDetected {
		t.Fatalf("scan state = %s: %v", f.report.State, f.report.Blockers)
	}
	p, err := BuildChrome(time.Now(), f.report, time.Hour)
	if err != nil {
		t.Fatalf("build chrome plan: %v", err)
	}
	if _, err := f.store.Save(p); err != nil {
		t.Fatalf("save chrome plan: %v", err)
	}
	f.plan = p
	f.now = p.CreatedAt.Add(time.Minute)
	return f
}

func (f *chromePlanFixture) options(active bool) Options {
	return Options{
		now:     func() time.Time { return f.now },
		Confirm: f.plan.PlanID,
		activity: func(context.Context) (bool, error) {
			return active, nil
		},
		verifyRoot: func(context.Context, string) (bool, error) { return true, nil },
		Store:      &f.store,
	}
}

func TestBuildChromeCreatesPlan(t *testing.T) {
	f := newChromePlanFixture(t)
	p := f.plan
	if p.SchemaVersion != SchemaVersion || p.PolicyVersion != ChromePolicyVersion {
		t.Fatalf("versions: schema %d policy %q", p.SchemaVersion, p.PolicyVersion)
	}
	if p.Product != native.ChromeProduct || p.AdapterID != native.ChromeAdapterID {
		t.Fatalf("product identity: %+v", p)
	}
	if len(p.Targets) != len(f.entries) {
		t.Fatalf("targets = %d, want %d", len(p.Targets), len(f.entries))
	}
	var reclaim uint64
	for _, target := range p.Targets {
		reclaim += target.Allocated
	}
	if p.EstimatedReclaimMax != reclaim || reclaim == 0 {
		t.Fatalf("reclaim = %d, want %d", p.EstimatedReclaimMax, reclaim)
	}
	if len(p.Directories) != 5 {
		t.Fatalf("directories = %+v, want both leaf chains", p.Directories)
	}
	if !strings.Contains(strings.Join(p.Preconditions, ";"), "never quit") {
		t.Fatalf("preconditions do not state the no-signal policy: %v", p.Preconditions)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestBuildChromeRejectsRunningBrowser(t *testing.T) {
	f := newChromePlanFixture(t)
	report := f.report
	report.BrowserActive = true
	if _, err := BuildChrome(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("running browser must refuse planning, got %v", err)
	}
}

func TestBuildChromeRejectsPipShapedTarget(t *testing.T) {
	f := newChromePlanFixture(t)
	report := f.report
	report.Targets[0].RelativePath = "wheels/ac/d0/79/8e2e/demo.whl"
	if _, err := BuildChrome(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("pip-shaped chrome target must be refused, got %v", err)
	}
}

func TestApplyChromeRequiresInactivity(t *testing.T) {
	f := newChromePlanFixture(t)
	report, err := Apply(context.Background(), f.plan, f.options(true))
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("apply with active browser = %v, status %s", err, report.Status)
	}
	for _, path := range f.entries {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("active browser must not remove %q: %v", path, err)
		}
	}
}

func TestApplyChromeRemovesOnlyGeneratedEntries(t *testing.T) {
	f := newChromePlanFixture(t)
	report, err := Apply(context.Background(), f.plan, f.options(false))
	if err != nil {
		t.Fatalf("apply: %v (%+v)", err, report.Preflight)
	}
	if report.Status != "completed" || report.Planned != len(f.entries) ||
		report.Executed != len(f.entries) || report.Failed != 0 || report.Partial {
		t.Fatalf("unexpected execution report: %+v", report)
	}
	for _, path := range f.entries {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("planned entry still present: %q (%v)", path, err)
		}
	}
	for _, path := range f.kept {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("preserved file removed: %q (%v)", path, err)
		}
	}
	if report.FreeSpaceDelta == nil {
		t.Fatal("free-space delta must be measured independently of removed allocation")
	}
	if _, err := Apply(context.Background(), f.plan, f.options(false)); err == nil {
		t.Fatal("repeated chrome apply must be rejected")
	}
}

func TestApplyChromeRejectsTamperedTarget(t *testing.T) {
	f := newChromePlanFixture(t)
	if err := os.WriteFile(f.entries[0], make([]byte, 1), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options(false))
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("tampered target = %v, status %s", err, report.Status)
	}
	for _, path := range f.entries[1:] {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("preflight failure must remove nothing: %q", path)
		}
	}
}
