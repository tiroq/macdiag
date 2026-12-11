package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

type applyFixture struct {
	root  string
	cache string
	store Store
	plan  Plan
	now   time.Time
	one   string
	two   string
}

func newApplyFixture(t *testing.T) *applyFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve root: %v", err)
	}
	cache := filepath.Join(root, "pip-cache")
	f := &applyFixture{root: root, cache: cache, store: Store{Dir: filepath.Join(root, "plans")}}
	for _, dir := range []string{
		filepath.Join(cache, "wheels", filepath.FromSlash(testChain)),
		filepath.Join(cache, "wheels", filepath.FromSlash(testChainTwo)),
		filepath.Join(cache, "http-v2", "aa"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.one = filepath.Join(cache, "wheels", filepath.FromSlash(testChain), "one-1.0-py3-none-any.whl")
	f.two = filepath.Join(cache, "wheels", filepath.FromSlash(testChainTwo), "two-1.0-py3-none-any.whl")
	for _, path := range []string{f.one, f.two} {
		if err := os.WriteFile(path, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := reportFor(t, cache, f.one, f.two)
	p, err := Build(time.Now(), report, time.Hour)
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	if _, err := f.store.Save(p); err != nil {
		t.Fatalf("save plan: %v", err)
	}
	f.plan = p
	f.now = p.CreatedAt.Add(time.Minute)
	return f
}

func reportFor(t *testing.T, cache string, paths ...string) native.PipReport {
	t.Helper()
	info, err := os.Lstat(cache)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("cache metadata unavailable")
	}
	report := native.PipReport{
		SchemaVersion:      native.SchemaVersion,
		AdapterID:          native.PipAdapterID,
		AdapterVersion:     native.PipAdapterVersion,
		Product:            native.PipProduct,
		State:              native.StateDetected,
		CacheRoot:          cache,
		CacheCanonicalRoot: cache,
		CacheDevice:        uint64(stat.Dev),
		CacheInode:         uint64(stat.Ino),
	}
	directories := make(map[string]struct{})
	for _, path := range paths {
		relative, err := filepath.Rel(cache, path)
		if err != nil {
			t.Fatal(err)
		}
		relative = filepath.ToSlash(relative)
		for _, ancestor := range native.PathAncestors(relative) {
			if _, done := directories[ancestor]; done {
				continue
			}
			directories[ancestor] = struct{}{}
			dirInfo, err := os.Lstat(filepath.Join(cache, filepath.FromSlash(ancestor)))
			if err != nil {
				t.Fatal(err)
			}
			dirStat, ok := dirInfo.Sys().(*syscall.Stat_t)
			if !ok {
				t.Fatal("directory metadata unavailable")
			}
			report.Directories = append(report.Directories, native.CacheDirectory{
				Path: filepath.Join(cache, filepath.FromSlash(ancestor)), RelativePath: ancestor,
				Device: uint64(dirStat.Dev), Inode: uint64(dirStat.Ino),
			})
		}
		fileInfo, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		fileStat, ok := fileInfo.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("file metadata unavailable")
		}
		parentInfo, err := os.Lstat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		parentStat, ok := parentInfo.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatal("parent metadata unavailable")
		}
		report.Targets = append(report.Targets, native.CacheTarget{
			Path:            path,
			RelativePath:    relative,
			FileType:        "regular",
			Device:          uint64(fileStat.Dev),
			Inode:           uint64(fileStat.Ino),
			ParentDevice:    uint64(parentStat.Dev),
			ParentInode:     uint64(parentStat.Ino),
			LinkCount:       uint64(fileStat.Nlink),
			Size:            uint64(fileInfo.Size()),
			Allocated:       uint64(fileStat.Blocks) * 512,
			ModTimeUnixNano: fileInfo.ModTime().UnixNano(),
		})
	}
	return report
}

func (f *applyFixture) options() Options {
	return Options{
		now:     func() time.Time { return f.now },
		Confirm: f.plan.PlanID,
		activity: func(context.Context) (bool, error) {
			return false, nil
		},
		verifyRoot: func(context.Context, string) (bool, error) { return true, nil },
		Store:      &f.store,
	}
}

func TestApplyRemovesOnlyPlannedWheelFiles(t *testing.T) {
	f := newApplyFixture(t)
	unplanned := filepath.Join(filepath.Dir(f.one), "keep-9.0-py3-none-any.whl")
	if err := os.WriteFile(unplanned, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(filepath.Dir(f.one), "origin.json")
	if err := os.WriteFile(origin, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	httpFile := filepath.Join(f.cache, "http-v2", "aa", "body")
	if err := os.WriteFile(httpFile, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(f.cache, "pip.conf")
	if err := os.WriteFile(config, []byte("config"), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := Apply(context.Background(), f.plan, f.options())
	if err != nil {
		t.Fatalf("apply: %v (report %+v)", err, report)
	}
	if report.Status != "completed" || report.Partial || report.Executed != 2 || report.Failed != 0 || report.Skipped != 0 {
		t.Fatalf("report: %+v", report)
	}
	for _, path := range []string{f.one, f.two} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("planned target still present: %s", path)
		}
	}
	for _, path := range []string{unplanned, origin, httpFile, config} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unplanned file removed: %s: %v", path, err)
		}
	}
	for _, dir := range []string{
		filepath.Dir(f.one), filepath.Dir(f.two),
		filepath.Join(f.cache, "wheels", "ac"), filepath.Join(f.cache, "wheels"),
	} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("directory removed: %s", dir)
		}
	}
	if report.ObservedAllocatedBytes == 0 {
		t.Fatalf("observed allocation missing")
	}
	if report.FreeBytesBefore == nil || report.FreeBytesAfter == nil || report.FreeSpaceDelta == nil {
		t.Fatalf("free-space accounting missing: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(f.store.Dir, f.plan.PlanID+".json")); !os.IsNotExist(err) {
		t.Fatalf("plan should be marked executed")
	}
	if _, err := f.store.Load(f.plan.PlanID); err == nil {
		t.Fatalf("executed plan should not load")
	}
}

func TestApplyRejectsTamperedPlan(t *testing.T) {
	f := newApplyFixture(t)
	tampered := f.plan
	tampered.Targets = append([]Target{}, f.plan.Targets...)
	tampered.Targets[0].Size++
	report, err := Apply(context.Background(), tampered, f.options())
	if !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("expected rejection, got %v", err)
	}
	if report.Status != "rejected" {
		t.Fatalf("status: %s", report.Status)
	}
	for _, path := range []string{f.one, f.two} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("tampered plan removed %s", path)
		}
	}
}

func TestApplyRejectsEmptyPlan(t *testing.T) {
	f := newApplyFixture(t)
	empty := f.plan
	empty.Targets = nil
	empty.Directories = nil
	empty.EstimatedReclaimMax = 0
	digest, err := empty.computeDigest()
	if err != nil {
		t.Fatal(err)
	}
	empty.Digest = digest
	empty.PlanID = planIDFor(digest)
	report, err := Apply(context.Background(), empty, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("empty plan must be rejected, got %v %+v", err, report)
	}
	for _, path := range []string{f.one, f.two} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("empty plan removed %s", path)
		}
	}
}

func TestApplyRejectsExpiredPlan(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	opts.now = func() time.Time { return f.plan.ExpiresAt }
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("expected expiry rejection, got %v %+v", err, report)
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("expired plan removed files")
	}
}

func TestApplyRejectsModifiedTargetBeforeAnyRemoval(t *testing.T) {
	f := newApplyFixture(t)
	if err := os.WriteFile(f.two, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("expected modified target rejection, got %v %+v", err, report)
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("modified-target plan partially removed files")
	}
}

func TestApplyRequiresExactConfirmation(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	opts.Confirm = ""
	opts.Input = strings.NewReader(f.plan.PlanID + "\n")
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("expected confirmation rejection, got %v", err)
	}

	opts.Confirm = "plan-ffffffffffffffff"
	if _, err := Apply(context.Background(), f.plan, opts); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("wrong confirmation should be rejected")
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("confirmation failure removed files")
	}
}

func TestApplyRejectsConcurrentActivity(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	opts.activity = func(context.Context) (bool, error) { return true, nil }
	if _, err := Apply(context.Background(), f.plan, opts); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("active pip should reject")
	}
	opts.activity = func(context.Context) (bool, error) { return false, errors.New("ps unavailable") }
	if _, err := Apply(context.Background(), f.plan, opts); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("unknown activity should reject")
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("activity rejection removed files")
	}
}

func TestApplyRejectsUnverifiedRoot(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	opts.verifyRoot = func(context.Context, string) (bool, error) { return false, nil }
	if _, err := Apply(context.Background(), f.plan, opts); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("unverified root should reject")
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("root rejection removed files")
	}
}

func TestApplyRejectsTransientMarker(t *testing.T) {
	f := newApplyFixture(t)
	marker := filepath.Join(filepath.Dir(f.one), "one.whl.lock")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("transient marker should reject")
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("marker rejection removed files")
	}
}

func TestApplyRejectsNestedTransientMarker(t *testing.T) {
	f := newApplyFixture(t)
	// A marker on an intermediate hash directory blocks the whole chain.
	marker := filepath.Join(f.cache, "wheels", "ac", "d0", "hash.lock")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("nested transient marker should reject")
	}
	if _, err := os.Stat(f.one); err != nil {
		t.Fatalf("marker rejection removed files")
	}
}

func TestApplyRejectsSymlinkAndHardlinkTargets(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		f := newApplyFixture(t)
		if err := os.Remove(f.one); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(f.root, "outside")
		if err := os.WriteFile(outside, make([]byte, 8192), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, f.one); err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
			t.Fatalf("symlink target should reject")
		}
		if _, err := os.Lstat(outside); err != nil {
			t.Fatalf("symlink target content removed")
		}
	})

	t.Run("hardlink", func(t *testing.T) {
		f := newApplyFixture(t)
		alias := filepath.Join(filepath.Dir(f.one), "alias.whl")
		if err := os.Link(f.one, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
			t.Fatalf("hardlinked target should reject")
		}
		if _, err := os.Stat(f.one); err != nil {
			t.Fatalf("hardlink rejection removed files")
		}
	})
}

func TestApplyRejectsReplacedAncestor(t *testing.T) {
	f := newApplyFixture(t)
	leaf := filepath.Dir(f.one)
	old := leaf + "-old"
	if err := os.Rename(leaf, old); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	// A fresh directory with the same name and a symlink to the old wheel:
	// the planned ancestor identity no longer holds.
	if err := os.Symlink(filepath.Join(old, filepath.Base(f.one)), f.one); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("replaced ancestor should reject")
	}
	if _, err := os.Stat(filepath.Join(old, filepath.Base(f.one))); err != nil {
		t.Fatalf("ancestor replacement test lost files")
	}
	if _, err := os.Stat(f.two); err != nil {
		t.Fatalf("rejection removed unrelated target")
	}
}

func TestApplyRejectsSymlinkedAncestor(t *testing.T) {
	f := newApplyFixture(t)
	leaf := filepath.Dir(f.one)
	moved := leaf + "-moved"
	if err := os.Rename(leaf, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, leaf); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("symlinked ancestor should reject")
	}
	if _, err := os.Stat(filepath.Join(moved, filepath.Base(f.one))); err != nil {
		t.Fatalf("symlinked ancestor test lost files")
	}
}

func TestApplyRejectsReplacedCacheRoot(t *testing.T) {
	f := newApplyFixture(t)
	old := f.cache + "-old"
	if err := os.Rename(f.cache, old); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), f.plan, f.options()); !errors.Is(err, ErrSafetyRejected) {
		t.Fatalf("replaced root should reject")
	}
	if _, err := os.Stat(filepath.Join(old, "wheels", filepath.FromSlash(testChain), "one-1.0-py3-none-any.whl")); err != nil {
		t.Fatalf("root replacement test lost files")
	}
}

func TestApplyPartialFailure(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	calls := 0
	opts.remove = func(root *os.Root, name string) error {
		calls++
		if calls == 1 {
			return errors.New("simulated unlink failure")
		}
		return root.Remove(name)
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial error, got %v", err)
	}
	if !report.Partial || report.Status != "partial" || report.Failed != 1 || report.Executed != 1 {
		t.Fatalf("report: %+v", report)
	}
	if _, err := os.Stat(f.one); err != nil && !os.IsNotExist(err) {
		t.Fatalf("first target: %v", err)
	}
	if _, err := os.Stat(f.two); !os.IsNotExist(err) {
		t.Fatalf("second target should be removed")
	}
}

func TestApplyMarkerAppearingMidExecutionSkipsRemainingTargets(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	opts.remove = func(root *os.Root, name string) error {
		if err := root.Remove(name); err != nil {
			return err
		}
		marker := filepath.Join(filepath.Dir(f.two), "late.lock")
		return os.WriteFile(marker, nil, 0o644)
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial error, got %v", err)
	}
	if report.Executed != 1 || report.Skipped != 1 || report.Failed != 0 {
		t.Fatalf("report: %+v", report)
	}
	if _, err := os.Stat(f.two); err != nil {
		t.Fatalf("late marker must block remaining target: %v", err)
	}
}

func TestApplyRepeatedExecutionRejected(t *testing.T) {
	f := newApplyFixture(t)
	if _, err := Apply(context.Background(), f.plan, f.options()); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("repeated apply should reject, got %v", err)
	}
}

// TestApplyStopsWhenActivityStartsMidExecution proves the executor does not
// rely on the activity checks taken before mutation: a package manager starting
// after the first removal stops the remaining operations.
func TestApplyStopsWhenActivityStartsMidExecution(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	clock := f.now
	probes := 0
	opts.now = func() time.Time { return clock }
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
		clock = clock.Add(time.Second)
		return nil
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial execution, got %v", err)
	}
	if removed != 1 || report.Executed != 1 || report.Skipped != 1 || report.Failed != 0 {
		t.Fatalf("executor did not stop after the browser started: %+v", report)
	}
	if !strings.Contains(report.StopReason, "activity detected during removal") {
		t.Fatalf("stop reason = %q", report.StopReason)
	}
	if _, err := os.Stat(f.two); err != nil {
		t.Fatalf("remaining target must be preserved: %v", err)
	}
	if report.Operations[len(report.Operations)-1].Status != "skipped" {
		t.Fatalf("remaining operation must be reported as skipped: %+v", report.Operations)
	}
}

// TestApplyFailsClosedWhenActivityProbeFailsMidExecution proves an unprovable
// inactivity state during removal stops further operations.
func TestApplyFailsClosedWhenActivityProbeFailsMidExecution(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	clock := f.now
	probes := 0
	opts.now = func() time.Time { return clock }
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
		clock = clock.Add(time.Second)
		return nil
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("expected partial execution, got %v", err)
	}
	if report.Executed != 1 || report.Skipped != 1 || !strings.Contains(report.StopReason, "cannot be disproven") {
		t.Fatalf("probe failure must fail closed: %+v", report)
	}
	if _, err := os.Stat(f.two); err != nil {
		t.Fatalf("remaining target must be preserved: %v", err)
	}
}

// TestApplyKeepsRevalidatingEveryPipTarget pins the pip batch policy: each
// wheel unlink is still preceded by its own ancestor and marker revalidation.
func TestApplyKeepsRevalidatingEveryPipTarget(t *testing.T) {
	if got := pipPolicy.batchSize; got != 1 {
		t.Fatalf("pip batch size = %d, want per-target revalidation", got)
	}
	f := newApplyFixture(t)
	marker := filepath.Join(filepath.Dir(f.two), "two.whl.tmp")
	opts := f.options()
	opts.remove = func(root *os.Root, name string) error {
		if err := root.Remove(name); err != nil {
			return err
		}
		return os.WriteFile(marker, nil, 0o644)
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) || report.Executed != 1 || report.Skipped != 1 {
		t.Fatalf("marker must block the next pip target in the same run: %v %+v", err, report)
	}
}

func TestApplyCancelledExecutionIsInterrupted(t *testing.T) {
	f := newApplyFixture(t)
	opts := f.options()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report, err := Apply(ctx, f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("cancelled apply error = %v, want partial execution", err)
	}
	if report.Status != "interrupted" || !report.Partial || report.StopReason == "" {
		t.Fatalf("interrupted report: status=%q partial=%t stop=%q", report.Status, report.Partial, report.StopReason)
	}
	if report.Executed != 0 || report.Skipped != len(f.plan.Targets) {
		t.Fatalf("cancelled apply executed %d, skipped %d", report.Executed, report.Skipped)
	}
	for _, path := range []string{f.one, f.two} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("cancelled apply removed %s", path)
		}
	}
}
