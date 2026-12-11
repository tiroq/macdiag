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

type vscodePlanFixture struct {
	home     string
	userData string
	dataRoot string
	vsixRoot string
	commit   string
	store    Store
	report   native.VSCodeReport
	plan     Plan
	now      time.Time
}

func newVSCodePlanFixture(t *testing.T, entries, vsix int) *vscodePlanFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "Visual Studio Code.app")
	manifest := filepath.Join(app, "Contents", "Resources", "app")
	if err := os.MkdirAll(manifest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifest, "package.json"), []byte(`{"name":"Code","version":"1.150.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &vscodePlanFixture{
		home:     home,
		userData: filepath.Join(home, "Library", "Application Support", "Code"),
		commit:   strings.Repeat("a", 40),
		store:    Store{Dir: filepath.Join(home, "plans")},
	}
	f.dataRoot = filepath.Join(f.userData, native.VSCodeDataCacheName)
	f.vsixRoot = filepath.Join(f.userData, native.VSCodeVSIXCacheName)
	js := filepath.Join(f.dataRoot, f.commit, "chrome", "js")
	for _, dir := range []string{js, f.vsixRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for index := range entries {
		if err := os.WriteFile(filepath.Join(js, fmt.Sprintf("%016x_0", index)), make([]byte, 512), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for index := range vsix {
		name := fmt.Sprintf("publisher.ext%d-%d.0.0", index, index)
		if err := os.WriteFile(filepath.Join(f.vsixRoot, name), make([]byte, 256), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.planCache(t, app)
	return f
}

func (f *vscodePlanFixture) planCache(t *testing.T, app string) {
	t.Helper()
	f.report = native.NewVSCodeAdapter(native.VSCodeOptions{
		Home:    f.home,
		AppPath: app,
		BundleID: func(context.Context, string) (string, error) {
			return native.VSCodeBundleIdentifier, nil
		},
		Processes: func(context.Context) ([]native.VSCodeProcess, error) { return nil, nil },
		Now:       func() time.Time { return time.Unix(1700000000, 0) },
	}).Scan(context.Background())
	if f.report.State != native.StateDetected {
		t.Fatalf("scan state = %s: %v", f.report.State, f.report.Blockers)
	}
	p, err := BuildVSCode(time.Now(), f.report, time.Hour)
	if err != nil {
		t.Fatalf("build vscode plan: %v", err)
	}
	if _, err := f.store.Save(p); err != nil {
		t.Fatalf("save vscode plan: %v", err)
	}
	f.plan = p
	f.now = p.CreatedAt.Add(time.Minute)
}

func (f *vscodePlanFixture) options() Options {
	return Options{
		now:        func() time.Time { return f.now },
		Confirm:    f.plan.PlanID,
		verifyRoot: func(context.Context, string) (bool, error) { return true, nil },
		activity:   func(context.Context) (bool, error) { return false, nil },
		Store:      &f.store,
	}
}

func TestVSCodePlanAndApplyPreserveProtectedData(t *testing.T) {
	f := newVSCodePlanFixture(t, 3, 2)
	protected := map[string]string{
		filepath.Join(f.userData, "User", "settings.json"):                                       `{"editor.fontSize":14}`,
		filepath.Join(f.userData, "User", "keybindings.json"):                                    `[]`,
		filepath.Join(f.userData, "User", "snippets", "go.json"):                                 `{}`,
		filepath.Join(f.userData, "User", "globalStorage", "state.vscdb"):                        `db`,
		filepath.Join(f.userData, "Backups", "untitled-1"):                                       `draft`,
		filepath.Join(f.userData, "Workspaces", "ws", "state.json"):                              `workspace`,
		filepath.Join(f.userData, "profiles", "default", "state.json"):                           `profile`,
		filepath.Join(f.userData, native.VSCodeDataCacheName, f.commit, "chrome", "js", "index"): `cache-index`,
		filepath.Join(f.vsixRoot, ".trash", "old.vsix"):                                          `trashed`,
		filepath.Join(f.vsixRoot, ".in-flight"):                                                  `partial download`,
	}
	for path, content := range protected {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	report, err := Apply(context.Background(), f.plan, f.options())
	if err != nil {
		t.Fatalf("apply: %v (%+v)", err, report)
	}
	if report.Status != "completed" || report.Partial || report.Executed != len(f.plan.Targets) {
		t.Fatalf("execution report: %+v", report)
	}
	for _, path := range []string{
		filepath.Join(f.dataRoot, f.commit, "chrome", "js", "0000000000000000_0"),
		filepath.Join(f.vsixRoot, "publisher.ext0-0.0.0"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("planned target survived: %s", path)
		}
	}
	for path, content := range protected {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("protected data removed: %s: %v", path, err)
		}
		if string(data) != content {
			t.Fatalf("protected data changed: %s", path)
		}
	}
}

func TestVSCodePlanRejectsActiveEditor(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	report := f.report
	report.AppActive = true
	report.Blockers = []string{"Visual Studio Code is running"}
	if _, err := BuildVSCode(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("active editor plan error = %v", err)
	}
}

func TestVSCodeApplyFailsClosedOnActivity(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	opts := f.options()
	opts.activity = func(context.Context) (bool, error) { return true, nil }
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("active apply error = %v, report %+v", err, report)
	}
	for _, target := range f.plan.Targets {
		if _, err := os.Lstat(filepath.Join(f.userData, filepath.FromSlash(target.RelativePath))); err != nil {
			t.Fatalf("rejected apply removed %s", target.RelativePath)
		}
	}
}

func TestVSCodeApplyStopsWhenEditorStartsDuringExecution(t *testing.T) {
	total := VSCodeBatchSize + 44
	f := newVSCodePlanFixture(t, total, 0)
	opts := f.options()
	probes := 0
	opts.activity = func(context.Context) (bool, error) {
		probes++
		return probes > 2, nil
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
		t.Fatalf("partial error = %v", err)
	}
	if report.Status != "partial" || report.Executed != VSCodeBatchSize || report.Skipped != total-VSCodeBatchSize {
		t.Fatalf("partial report: %+v", report)
	}
	if report.StopReason == "" {
		t.Fatal("partial execution lost its stop reason")
	}
}

func TestVSCodeApplyRejectsChangedIdentity(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	target := filepath.Join(f.userData, filepath.FromSlash(f.plan.Targets[0].RelativePath))
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime() == changed.ModTime() && info.Size() == changed.Size() {
		t.Fatal("fixture did not change the target identity")
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("changed identity error = %v, report %+v", err, report)
	}
}

func TestVSCodeApplyRejectsReplacedAncestor(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	leaf := filepath.Join(f.dataRoot, f.commit, "chrome", "js")
	if err := os.RemoveAll(leaf); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("replaced ancestor error = %v, report %+v", err, report)
	}
}

func TestVSCodeBuildRejectsEmptyInventory(t *testing.T) {
	empty := native.VSCodeReport{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.VSCodeAdapterID,
		AdapterVersion: native.VSCodeAdapterVersion,
		Product:        native.VSCodeProduct,
		State:          native.StateDetected,
		CacheRoot:      t.TempDir(),
		CanonicalRoot:  "",
	}
	empty.CanonicalRoot = empty.CacheRoot
	if _, err := BuildVSCode(time.Now(), empty, time.Hour); !errors.Is(err, ErrNoEligibleTargets) {
		t.Fatalf("empty inventory error = %v", err)
	}
}

func TestVSCodeBuildAccepts150kTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("large plan")
	}
	const total = 150000
	cache := filepath.Join(t.TempDir(), "Code")
	report := native.VSCodeReport{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.VSCodeAdapterID,
		AdapterVersion: native.VSCodeAdapterVersion,
		Product:        native.VSCodeProduct,
		State:          native.StateDetected,
		CacheRoot:      cache,
		CanonicalRoot:  cache,
		CacheDevice:    1,
		CacheInode:     2,
		Directories: []native.CacheDirectory{
			{RelativePath: "CachedData", Device: 1, Inode: 10},
			{RelativePath: "CachedData/" + strings.Repeat("a", 40), Device: 1, Inode: 11},
			{RelativePath: "CachedData/" + strings.Repeat("a", 40) + "/chrome", Device: 1, Inode: 12},
			{RelativePath: "CachedData/" + strings.Repeat("a", 40) + "/chrome/js", Device: 1, Inode: 13},
		},
		Targets: make([]native.CacheTarget, total),
	}
	for index := range total {
		report.Targets[index] = native.CacheTarget{
			RelativePath:    fmt.Sprintf("CachedData/%s/chrome/js/%016x_0", strings.Repeat("a", 40), index),
			FileType:        "regular",
			Device:          1,
			Inode:           uint64(1000 + index),
			ParentDevice:    1,
			ParentInode:     13,
			LinkCount:       1,
			Size:            512,
			Allocated:       512,
			ModTimeUnixNano: 1700000000000000000,
		}
	}
	p, err := BuildVSCode(time.Now(), report, time.Hour)
	if err != nil {
		t.Fatalf("build 150k vscode plan: %v", err)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(p.Targets) != total {
		t.Fatalf("targets = %d", len(p.Targets))
	}
	store := Store{Dir: filepath.Join(t.TempDir(), "plans")}
	if _, err := store.Save(p); err != nil {
		t.Fatalf("persist 150k vscode plan: %v", err)
	}
	if _, err := store.Load(p.PlanID); err != nil {
		t.Fatalf("load 150k vscode plan: %v", err)
	}
}

func TestVSCodeApplyReportsPartialRemovalFailure(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	opts := f.options()
	opts.remove = func(root *os.Root, name string) error {
		if strings.HasSuffix(name, "0000000000000001_0") {
			return errors.New("simulated removal failure")
		}
		return root.Remove(name)
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("partial removal error = %v", err)
	}
	if report.Status != "partial" || report.Failed != 1 || report.Executed != 1 {
		t.Fatalf("partial removal report: %+v", report)
	}
}

func TestVSCodeBuildRejectsPathsOutsideCacheShapes(t *testing.T) {
	cache := t.TempDir()
	for _, relative := range []string{
		"User/settings.json",
		"CachedExtensionVSIXs/../User/settings.json",
		"CachedData/" + strings.Repeat("a", 40) + "/chrome/js/../../../../etc/passwd",
		"CachedData/" + strings.Repeat("a", 40) + "/chrome/js/index",
		"Backups/untitled",
		"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.sigzip",
		"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.SIGZIP",
		"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.tmp",
		"CachedExtensionVSIXs/ms-python.python-2026.14.0-darwin-arm64.lock",
		"CachedExtensionVSIXs/golang.go-0.58.0.sigzip",
		"CachedExtensionVSIXs/golang.go-0.58.0.tmp",
		"CachedExtensionVSIXs/golang.go-0.58.0.incomplete",
		"CachedExtensionVSIXs/.trash/old.vsix",
		"CachedExtensionVSIXs/.download",
	} {
		report := native.VSCodeReport{
			SchemaVersion:  native.SchemaVersion,
			AdapterID:      native.VSCodeAdapterID,
			AdapterVersion: native.VSCodeAdapterVersion,
			Product:        native.VSCodeProduct,
			State:          native.StateDetected,
			CacheRoot:      cache,
			CanonicalRoot:  cache,
			CacheDevice:    1,
			CacheInode:     2,
			Directories: []native.CacheDirectory{
				{RelativePath: "CachedData", Device: 1, Inode: 10},
				{RelativePath: "CachedExtensionVSIXs", Device: 1, Inode: 11},
			},
			Targets: []native.CacheTarget{{
				RelativePath: relative, FileType: "regular", Device: 1, Inode: 3,
				ParentDevice: 1, ParentInode: 10, LinkCount: 1, Size: 1, Allocated: 512,
			}},
		}
		_, err := BuildVSCode(time.Now(), report, time.Hour)
		if err == nil {
			t.Fatalf("unsafe path accepted: %s", relative)
		}
		if !errors.Is(err, ErrPlanInvalid) || !strings.Contains(err.Error(), "outside the vscode cache shape") {
			t.Fatalf("unsafe path %q was not rejected by the shared shape gate: %v", relative, err)
		}
	}
}

func TestVSCodeApplyRejectsReLinkedTarget(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	target := filepath.Join(f.userData, filepath.FromSlash(f.plan.Targets[0].RelativePath))
	if err := os.Link(target, filepath.Join(filepath.Dir(target), "0000000000000009_0")); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("re-linked target error = %v, report %+v", err, report)
	}
}

func TestVSCodeApplyRejectsSymlinkedAncestor(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	commitDir := filepath.Join(f.dataRoot, f.commit)
	moved := filepath.Join(f.home, "moved-commit")
	if err := os.Rename(commitDir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, commitDir); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("symlinked ancestor error = %v, report %+v", err, report)
	}
}

func TestVSCodeApplyRejectsWrongConfirmationAndExpiry(t *testing.T) {
	f := newVSCodePlanFixture(t, 2, 0)
	wrong := f.options()
	wrong.Confirm = "plan-0000000000000000"
	if report, err := Apply(context.Background(), f.plan, wrong); !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("wrong confirmation error = %v", err)
	}
	expired := f.options()
	expired.now = func() time.Time { return f.plan.ExpiresAt.Add(time.Second) }
	if report, err := Apply(context.Background(), f.plan, expired); !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("expired plan error = %v", err)
	}
}
