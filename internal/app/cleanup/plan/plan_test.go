package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

func testTarget(relative string, allocated uint64) native.PipTarget {
	return native.PipTarget{
		RelativePath:    relative,
		FileType:        "regular",
		Device:          1,
		Inode:           2,
		ParentDevice:    1,
		ParentInode:     3,
		LinkCount:       1,
		Size:            allocated,
		Allocated:       allocated,
		ModTimeUnixNano: 1700000000000000000,
	}
}

func testReport(cache string, targets ...native.PipTarget) native.PipReport {
	return native.PipReport{
		SchemaVersion:      native.SchemaVersion,
		AdapterID:          native.PipAdapterID,
		AdapterVersion:     native.PipAdapterVersion,
		Product:            native.PipProduct,
		State:              native.StateDetected,
		CacheRoot:          cache,
		CacheCanonicalRoot: cache,
		Targets:            targets,
	}
}

func TestBuildCreatesBoundedImmutablePlan(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	cache := filepath.Join(string(filepath.Separator), "tmp", "pip-cache")
	report := testReport(cache,
		testTarget("wheels/abcdef01/one-1.0-py3-none-any.whl", 4096),
		testTarget("wheels/abcdef01/two-1.0-py3-none-any.whl", 2048),
	)
	report.Blocked = []native.PipBlocked{{RelativePath: "wheels/abcdef01/a.lock", Reason: "transient"}}

	p, err := Build(now, report, time.Hour)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if p.SchemaVersion != SchemaVersion || p.PolicyVersion != PolicyVersion {
		t.Fatalf("versions: %+v", p)
	}
	if p.EstimatedReclaimMin != 0 || p.EstimatedReclaimMax != 6144 {
		t.Fatalf("reclaim = %d..%d", p.EstimatedReclaimMin, p.EstimatedReclaimMax)
	}
	if len(p.Blocked) != 1 || len(p.Preconditions) == 0 {
		t.Fatalf("blocked/preconditions missing: %+v", p)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := p.ValidateWindow(now.Add(time.Minute)); err != nil {
		t.Fatalf("window: %v", err)
	}
	if !planIDPattern.MatchString(p.PlanID) || p.PlanID != planIDFor(p.Digest) {
		t.Fatalf("plan id: %q digest=%q", p.PlanID, p.Digest)
	}
}

func TestBuildRejectsUnsafeReports(t *testing.T) {
	cache := filepath.Join(string(filepath.Separator), "tmp", "pip-cache")
	tests := []struct {
		name   string
		mutate func(*native.PipReport)
	}{
		{name: "wrong product", mutate: func(r *native.PipReport) { r.Product = "homebrew" }},
		{name: "missing product", mutate: func(r *native.PipReport) { r.State = native.StateMissing }},
		{name: "active transactions", mutate: func(r *native.PipReport) { r.ActiveTransactions = true }},
		{name: "blockers", mutate: func(r *native.PipReport) { r.Blockers = []string{"cache unreadable"} }},
		{name: "outside wheel shape", mutate: func(r *native.PipReport) {
			r.Targets = []native.PipTarget{testTarget("http-v2/aa/body", 1)}
		}},
		{name: "parent traversal", mutate: func(r *native.PipReport) {
			r.Targets = []native.PipTarget{testTarget("wheels/../x.whl", 1)}
		}},
		{name: "dot hash dir", mutate: func(r *native.PipReport) {
			r.Targets = []native.PipTarget{testTarget("wheels/./x.whl", 1)}
		}},
		{name: "dotdot filename", mutate: func(r *native.PipReport) {
			r.Targets = []native.PipTarget{testTarget("wheels/abcdef01/..", 1)}
		}},
		{name: "hardlink target", mutate: func(r *native.PipReport) {
			target := testTarget("wheels/abcdef01/one.whl", 1)
			target.LinkCount = 2
			r.Targets = []native.PipTarget{target}
		}},
		{name: "duplicate", mutate: func(r *native.PipReport) {
			target := testTarget("wheels/abcdef01/one.whl", 1)
			r.Targets = []native.PipTarget{target, target}
		}},
		{name: "different canonical root", mutate: func(r *native.PipReport) { r.CacheCanonicalRoot = "/tmp/other-cache" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := testReport(cache, testTarget("wheels/abcdef01/one.whl", 1))
			tc.mutate(&report)
			if _, err := Build(time.Now(), report, time.Hour); err == nil {
				t.Fatalf("expected rejection")
			}
		})
	}
}

func TestPlanLimit(t *testing.T) {
	targets := make([]native.PipTarget, MaxTargets+1)
	for index := range targets {
		targets[index] = testTarget("wheels/abcdef01/"+string(rune('a'+index%26))+".whl", 1)
	}
	// Duplicates would be rejected first, so make names unique.
	for index := range targets {
		targets[index].RelativePath = "wheels/abcdef01/" + time.Unix(int64(index), 0).Format("150405.000000000") + ".whl"
	}
	report := testReport("/tmp/pip-cache", targets...)
	if _, err := Build(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("expected plan limit, got %v", err)
	}
}

func TestValidateFormatDetectsTampering(t *testing.T) {
	p, err := Build(time.Now(), testReport("/tmp/pip-cache", testTarget("wheels/abcdef01/one.whl", 4096)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	tampered := p
	tampered.EstimatedReclaimMax++
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected estimate tamper rejection")
	}
	tampered = p
	tampered.Targets = append([]Target{}, p.Targets...)
	tampered.Targets[0].Inode++
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected target tamper rejection")
	}
	tampered = p
	tampered.PlanID = "plan-ffffffffffffffff"
	if err := tampered.ValidateFormat(); err == nil {
		t.Fatalf("expected plan id tamper rejection")
	}

	// A forged plan can recompute its own digest, so path shape is a separate
	// guard from integrity.
	forged := p
	forged.Targets = append([]Target{}, p.Targets...)
	forged.Targets[0].RelativePath = "wheels/../outside.whl"
	digest, err := forged.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	forged.Digest = digest
	forged.PlanID = planIDFor(digest)
	if err := forged.ValidateFormat(); err == nil {
		t.Fatalf("expected traversal path rejection even with a recomputed digest")
	}
}

func TestValidateWindow(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	p, err := Build(now, testReport("/tmp/pip-cache", testTarget("wheels/abcdef01/one.whl", 1)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateWindow(now.Add(-time.Second)); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("future plan should be invalid, got %v", err)
	}
	if err := p.ValidateWindow(now.Add(time.Minute)); !errors.Is(err, ErrPlanExpired) {
		t.Fatalf("expired plan should be rejected, got %v", err)
	}
}

func TestStoreRoundTripAndTamper(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	p, err := Build(now, testReport("/tmp/pip-cache", testTarget("wheels/abcdef01/one.whl", 1)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Dir: t.TempDir()}
	path, err := store.Save(p)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("plan perm = %o, want 600", info.Mode().Perm())
	}
	loaded, err := store.Load(p.PlanID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.PlanID != p.PlanID || loaded.Digest != p.Digest {
		t.Fatalf("round trip mismatch")
	}

	tamperedPath := filepath.Join(store.Dir, "plan-0123456789abcdef.json")
	if err := os.WriteFile(tamperedPath, []byte(`{"plan_id":"plan-0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("plan-0123456789abcdef"); err == nil {
		t.Fatalf("malformed plan should be rejected")
	}

	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(p.PlanID); err == nil {
		t.Fatalf("group-writable plan should be rejected")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tamperedPath, path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(p.PlanID); err == nil {
		t.Fatalf("symlink plan should be rejected")
	}
}

func TestStoreSaveRejectsSymlinkDirectoryWithoutChmod(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "plans")
	if err := os.Symlink(shared, link); err != nil {
		t.Fatal(err)
	}
	p, err := Build(time.Now(), testReport("/tmp/pip-cache", testTarget("wheels/abcdef01/one.whl", 1)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{Dir: link}
	if _, err := store.Save(p); err == nil {
		t.Fatalf("symlinked plan directory should be rejected")
	}
	info, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("symlink target permissions changed to %o", info.Mode().Perm())
	}
}

func TestStoreRejectsInvalidID(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	for _, id := range []string{"", "../plan-0123456789abcdef", "plan-xyz", "/tmp/plan-0123456789abcdef"} {
		if _, err := store.Load(id); err == nil || !strings.Contains(err.Error(), "plan id") {
			t.Fatalf("id %q: expected rejection, got %v", id, err)
		}
	}
}

func TestDelta(t *testing.T) {
	if got := Delta(100, 250); got != 150 {
		t.Fatalf("delta = %d", got)
	}
	if got := Delta(250, 100); got != -150 {
		t.Fatalf("delta = %d", got)
	}
}
