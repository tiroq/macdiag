package plan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

type chromeCacheFixture struct {
	home    string
	cache   string
	entries []string
	store   Store
	report  native.ChromeReport
	plan    Plan
	now     time.Time
}

// newChromeCacheFixture builds a Chrome cache with n generated entry files in
// Default/Cache/Cache_Data and plans their removal.
func newChromeCacheFixture(t *testing.T, n int) *chromeCacheFixture {
	t.Helper()
	f := chromeCache(t, n)
	f.planCache(t)
	return f
}

// chromeCache creates the cache layout and entry files without scanning, so a
// test can add preserved objects before the plan is built.
func chromeCache(t *testing.T, n int) *chromeCacheFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve home: %v", err)
	}
	f := &chromeCacheFixture{home: home, store: Store{Dir: filepath.Join(home, "plans")}}
	f.cache = filepath.Join(home, "Library", "Caches", "Google", "Chrome")
	leaf := filepath.Join(f.cache, "Default", "Cache", "Cache_Data")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	f.entries = make([]string, 0, n)
	for index := range n {
		path := filepath.Join(leaf, fmt.Sprintf("%016x_0", index))
		if err := os.WriteFile(path, make([]byte, 512), 0o644); err != nil {
			t.Fatal(err)
		}
		f.entries = append(f.entries, path)
	}
	return f
}

// planCache scans the cache and plans the removal of its generated entries.
func (f *chromeCacheFixture) planCache(t *testing.T) {
	t.Helper()
	f.report = native.NewChromeAdapter(native.ChromeOptions{
		Home:      f.home,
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
}

func (f *chromeCacheFixture) options() Options {
	return Options{
		now:        func() time.Time { return f.now },
		Confirm:    f.plan.PlanID,
		verifyRoot: func(context.Context, string) (bool, error) { return true, nil },
		activity:   func(context.Context) (bool, error) { return false, nil },
		Store:      &f.store,
	}
}

// TestApplyChromeStopsWhenBrowserStartsDuringExecution proves that a browser
// starting after the first removals stops the remaining operations at the next
// batch boundary, and that the stop is reported accurately.
func TestApplyChromeStopsWhenBrowserStartsDuringExecution(t *testing.T) {
	total := ChromeBatchSize + 44
	f := newChromeCacheFixture(t, total)
	opts := f.options()
	probes := 0
	opts.activity = func(context.Context) (bool, error) {
		probes++
		return probes > 2, nil
	}
	removed := 0
	opts.remove = func(root *os.Root, name string) error {
		if err := root.Remove(name); err != nil {
			return err
		}
		removed++
		f.now = f.now.Add(time.Second)
		return nil
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial execution, got %v", err)
	}
	if removed != ChromeBatchSize || report.Executed != ChromeBatchSize {
		t.Fatalf("executed %d/%d, want one batch (%d)", removed, report.Executed, ChromeBatchSize)
	}
	if report.Skipped != total-ChromeBatchSize || report.Failed != 0 || !report.Partial || report.Status != "partial" {
		t.Fatalf("partial report: %+v", report)
	}
	if !strings.Contains(report.StopReason, "activity detected during removal") {
		t.Fatalf("stop reason = %q", report.StopReason)
	}
	remaining := 0
	for _, path := range f.entries {
		if _, err := os.Stat(path); err == nil {
			remaining++
		}
	}
	if remaining != total-ChromeBatchSize {
		t.Fatalf("remaining entries = %d, want %d", remaining, total-ChromeBatchSize)
	}
}

func TestApplyChromeFailsClosedWhenProcessProbeFailsMidExecution(t *testing.T) {
	total := ChromeBatchSize + 1
	f := newChromeCacheFixture(t, total)
	opts := f.options()
	probes := 0
	opts.activity = func(context.Context) (bool, error) {
		probes++
		if probes > 2 {
			return false, errors.New("ps unavailable")
		}
		return false, nil
	}
	opts.remove = func(root *os.Root, name string) error {
		if err := root.Remove(name); err != nil {
			return err
		}
		f.now = f.now.Add(time.Second)
		return nil
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial execution, got %v", err)
	}
	if report.Executed != ChromeBatchSize || report.Skipped != 1 {
		t.Fatalf("probe failure must stop the run: %+v", report)
	}
	if !strings.Contains(report.StopReason, "cannot be disproven") {
		t.Fatalf("stop reason = %q", report.StopReason)
	}
	if _, err := os.Stat(f.entries[total-1]); err != nil {
		t.Fatalf("remaining entry must be preserved: %v", err)
	}
}

func TestApplyChromeRejectsHardlinkedEntry(t *testing.T) {
	f := newChromeCacheFixture(t, 2)
	alias := filepath.Join(filepath.Dir(f.entries[0]), "alias_0")
	if err := os.Link(f.entries[0], alias); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("hardlinked entry = %v, status %s", err, report.Status)
	}
	for _, path := range []string{f.entries[0], f.entries[1]} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("hardlink rejection removed %q: %v", path, err)
		}
	}
}

func TestApplyChromeRejectsSymlinkedLeaf(t *testing.T) {
	f := newChromeCacheFixture(t, 2)
	leaf := filepath.Dir(f.entries[0])
	moved := leaf + "-moved"
	if err := os.Rename(leaf, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, leaf); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("symlinked leaf must reject, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(moved, filepath.Base(f.entries[0]))); err != nil {
		t.Fatalf("symlinked leaf test lost entries: %v", err)
	}
}

func TestApplyChromeRejectsReplacedProfile(t *testing.T) {
	f := newChromeCacheFixture(t, 2)
	profile := filepath.Join(f.cache, "Default")
	if err := os.Rename(profile, profile+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(profile, "Cache", "Cache_Data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("replaced profile must reject, got %v", err)
	}
}

// TestApplyChromePreservesProtectedCacheData pins what is never inventoried or
// removed, including cache index files that Chromium reconciles itself. The
// protected objects exist before the plan is built, so the plan-time assertion
// below can actually fail.
func TestApplyChromePreservesProtectedCacheData(t *testing.T) {
	f := chromeCache(t, 2)
	leaf := filepath.Join(f.cache, "Default", "Cache", "Cache_Data")
	protected := []string{
		filepath.Join(leaf, "index"),
		filepath.Join(leaf, "the-real-index"),
		filepath.Join(f.cache, "Default", "Cache", "No_Vary_Search", "journal.baj"),
		filepath.Join(f.cache, "Default", "OptGuideOnDeviceModel", "weights"),
		filepath.Join(f.cache, "Default", "GPUCache", "data_0"),
	}
	for _, path := range protected {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("preserved"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.planCache(t)
	report, err := Apply(context.Background(), f.plan, f.options())
	if err != nil {
		t.Fatalf("apply: %v (%+v)", err, report.Preflight)
	}
	for _, path := range protected {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("protected cache data removed: %q (%v)", path, err)
		}
	}
	for _, target := range f.plan.Targets {
		for _, path := range protected {
			if filepath.Join(f.cache, filepath.FromSlash(target.RelativePath)) == path {
				t.Fatalf("protected data planned for removal: %q", path)
			}
		}
	}
}
