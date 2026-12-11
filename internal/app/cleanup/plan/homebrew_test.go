package plan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

type homebrewPlanFixture struct {
	root      string
	downloads string
	cellar    string
	store     Store
	report    native.Report
	plan      Plan
	now       time.Time
}

func newHomebrewPlanFixture(t *testing.T, targets int) *homebrewPlanFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &homebrewPlanFixture{
		root:      root,
		downloads: filepath.Join(root, "downloads"),
		cellar:    filepath.Join(root, "Cellar"),
		store:     Store{Dir: filepath.Join(root, "plans")},
	}
	for _, dir := range []string{f.downloads, filepath.Join(f.cellar, "alpha", "1.0", "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.cellar, "alpha", "1.0", "bin", "alpha"), []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}

	rootStat := mustStat(t, root)
	downloadsStat := mustStat(t, f.downloads)
	inventory := &native.CacheInventory{
		Root:          root,
		CanonicalRoot: root,
		Device:        rootStat.dev,
		Inode:         rootStat.ino,
		State:         native.StateDetected,
		Targets:       make([]native.CacheTarget, 0, targets),
		Directories: []native.CacheDirectory{{
			Path: f.downloads, RelativePath: "downloads", Device: downloadsStat.dev, Inode: downloadsStat.ino,
		}},
	}
	for index := range targets {
		name := fmt.Sprintf("%064x--pkg-%d.tar.gz", index+1, index)
		path := filepath.Join(f.downloads, name)
		if err := os.WriteFile(path, make([]byte, 512), 0o644); err != nil {
			t.Fatal(err)
		}
		stat := mustStat(t, path)
		target := native.CacheTarget{
			Path:            path,
			RelativePath:    "downloads/" + name,
			Device:          stat.dev,
			Inode:           stat.ino,
			ParentDevice:    downloadsStat.dev,
			ParentInode:     downloadsStat.ino,
			LinkCount:       stat.nlink,
			Size:            uint64(stat.size),
			Allocated:       stat.allocated,
			ModTimeUnixNano: stat.mtime,
			FileType:        "regular",
		}
		inventory.Targets = append(inventory.Targets, target)
	}

	preserved := map[string]string{
		filepath.Join(f.downloads, strings.Repeat("b", 64)+"--formula.rb"):      "not a download artifact",
		filepath.Join(f.downloads, strings.Repeat("d", 64)+"--tool-darwin-x64"): "not a completed content-addressed download artifact",
	}
	for path, reason := range preserved {
		if err := os.WriteFile(path, make([]byte, 64), 0o644); err != nil {
			t.Fatal(err)
		}
		inventory.Blocked = append(inventory.Blocked, native.CacheBlocked{
			Path: path, RelativePath: "downloads/" + filepath.Base(path), Reason: reason,
		})
	}
	if len(inventory.Targets) > 0 {
		link := filepath.Join(f.downloads, strings.Repeat("e", 64)+"--alias-1.0.tar.gz")
		if err := os.Symlink(inventory.Targets[0].Path, link); err != nil {
			t.Fatal(err)
		}
		inventory.Blocked = append(inventory.Blocked, native.CacheBlocked{
			Path: link, RelativePath: "downloads/" + filepath.Base(link), Reason: "symlink; never followed or removed",
		})
	}
	// Top-level artifact references are preserved, never plan targets.
	reference := filepath.Join(root, "alpha--1.0.tar.gz")
	if err := os.Symlink(filepath.Join("downloads", filepath.Base(inventory.Targets[0].Path)), reference); err != nil {
		t.Fatal(err)
	}

	f.report = native.Report{
		SchemaVersion:  native.SchemaVersion,
		GeneratedAt:    time.Unix(1700000000, 0).UTC(),
		AdapterID:      native.HomebrewAdapterID,
		AdapterVersion: native.HomebrewAdapterVersion,
		Product:        native.HomebrewProduct,
		State:          native.StateDetected,
		Installations:  []native.Installation{{State: native.StateDetected, Prefix: root, CacheState: native.StateDetected, CacheCanonicalRoot: root}},
		Inventory:      inventory,
	}

	p, err := BuildHomebrew(time.Now(), f.report, time.Hour)
	if err != nil {
		t.Fatalf("build homebrew plan: %v", err)
	}
	if _, err := f.store.Save(p); err != nil {
		t.Fatalf("save homebrew plan: %v", err)
	}
	f.plan = p
	f.now = p.CreatedAt.Add(time.Minute)
	return f
}

type fileStat struct {
	dev, ino, nlink uint64
	size, mtime     int64
	allocated       uint64
}

func mustStat(t *testing.T, path string) fileStat {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat metadata unavailable: %s", path)
	}
	return fileStat{
		dev:       uint64(stat.Dev),
		ino:       uint64(stat.Ino),
		nlink:     uint64(stat.Nlink),
		size:      info.Size(),
		mtime:     info.ModTime().UnixNano(),
		allocated: uint64(stat.Blocks) * 512,
	}
}

func (f *homebrewPlanFixture) options() Options {
	return Options{
		now:        func() time.Time { return f.now },
		Confirm:    f.plan.PlanID,
		verifyRoot: func(context.Context, string) (bool, error) { return true, nil },
		activity:   func(context.Context) (bool, error) { return false, nil },
		Store:      &f.store,
	}
}

func TestHomebrewPlanAndApplyPreserveInstalledData(t *testing.T) {
	f := newHomebrewPlanFixture(t, 2)
	report, err := Apply(context.Background(), f.plan, f.options())
	if err != nil {
		t.Fatalf("apply: %v (%+v)", err, report)
	}
	if report.Status != "completed" || report.Partial || report.Executed != len(f.plan.Targets) {
		t.Fatalf("execution report: %+v", report)
	}
	for _, target := range f.plan.Targets {
		if _, err := os.Lstat(filepath.Join(f.root, filepath.FromSlash(target.RelativePath))); !os.IsNotExist(err) {
			t.Fatalf("planned target survived: %s", target.RelativePath)
		}
	}
	protected := []string{
		filepath.Join(f.cellar, "alpha", "1.0", "bin", "alpha"),
		filepath.Join(f.downloads, strings.Repeat("b", 64)+"--formula.rb"),
		filepath.Join(f.downloads, strings.Repeat("d", 64)+"--tool-darwin-x64"),
		filepath.Join(f.downloads, strings.Repeat("e", 64)+"--alias-1.0.tar.gz"),
		filepath.Join(f.root, "alpha--1.0.tar.gz"),
	}
	for _, path := range protected {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("protected path removed: %s: %v", path, err)
		}
	}
	if len(report.Blocked) != len(f.plan.Blocked) {
		t.Fatalf("blocked operations were not reported: %+v", report.Blocked)
	}
}

func TestHomebrewApplyRejectsActiveHomebrew(t *testing.T) {
	f := newHomebrewPlanFixture(t, 2)
	opts := f.options()
	opts.activity = func(context.Context) (bool, error) { return true, nil }
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("active apply error = %v, report %+v", err, report)
	}
	for _, target := range f.plan.Targets {
		if _, err := os.Lstat(filepath.Join(f.root, filepath.FromSlash(target.RelativePath))); err != nil {
			t.Fatalf("rejected apply removed %s", target.RelativePath)
		}
	}
}

func TestHomebrewApplyStopsWhenMarkerAppearsMidRun(t *testing.T) {
	total := HomebrewBatchSize + 5
	f := newHomebrewPlanFixture(t, total)
	opts := f.options()
	removed := 0
	opts.remove = func(root *os.Root, name string) error {
		if err := root.Remove(name); err != nil {
			return err
		}
		removed++
		if removed == HomebrewBatchSize {
			marker := filepath.Join(f.downloads, strings.Repeat("f", 64)+"--late-1.0.tar.gz.incomplete")
			if err := os.WriteFile(marker, []byte("partial"), 0o644); err != nil {
				return err
			}
		}
		return nil
	}
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrPartialExecution) {
		t.Fatalf("partial error = %v", err)
	}
	if report.Status != "partial" || report.Executed != HomebrewBatchSize || report.Skipped != total-HomebrewBatchSize {
		t.Fatalf("partial report: %+v", report)
	}
	var marked bool
	for _, operation := range report.Operations {
		if operation.Status == "skipped" && strings.Contains(operation.Reason, "transient activity marker") {
			marked = true
		}
	}
	if !marked {
		t.Fatalf("marker skip reason missing: %+v", report.Operations)
	}
}

func TestHomebrewApplyStopsWhenHomebrewStartsDuringExecution(t *testing.T) {
	total := HomebrewBatchSize + 2
	f := newHomebrewPlanFixture(t, total)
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
	if report.Status != "partial" || report.Executed != HomebrewBatchSize || report.Skipped != total-HomebrewBatchSize {
		t.Fatalf("partial report: %+v", report)
	}
	if !strings.Contains(report.StopReason, "activity") {
		t.Fatalf("stop reason missing activity: %q", report.StopReason)
	}
}

func TestHomebrewApplyRejectsChangedIdentity(t *testing.T) {
	f := newHomebrewPlanFixture(t, 2)
	target := filepath.Join(f.root, filepath.FromSlash(f.plan.Targets[0].RelativePath))
	if err := os.WriteFile(target, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("changed identity error = %v, report %+v", err, report)
	}
}

func TestHomebrewApplyRejectsSymlinkedDownloads(t *testing.T) {
	f := newHomebrewPlanFixture(t, 2)
	moved := filepath.Join(f.root, "moved-downloads")
	if err := os.Rename(f.downloads, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, f.downloads); err != nil {
		t.Fatal(err)
	}
	report, err := Apply(context.Background(), f.plan, f.options())
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("symlinked downloads error = %v, report %+v", err, report)
	}
}

func TestHomebrewApplyRejectsUnverifiedRoot(t *testing.T) {
	f := newHomebrewPlanFixture(t, 1)
	opts := f.options()
	opts.verifyRoot = func(context.Context, string) (bool, error) { return false, nil }
	report, err := Apply(context.Background(), f.plan, opts)
	if !errors.Is(err, ErrSafetyRejected) || report.Status != "rejected" {
		t.Fatalf("unverified root error = %v, report %+v", err, report)
	}
}

func TestBuildHomebrewRejectsForgedTargets(t *testing.T) {
	root := t.TempDir()
	sha := strings.Repeat("a", 64)
	for _, relative := range []string{
		"Cellar/alpha/1.0/bin/alpha",
		"Cask/tool/1.0/tool.dmg",
		"downloads/abc--x.tar.gz",
		"downloads/" + sha + "--x.rb",
		"downloads/" + sha + "--x",
		"downloads/" + sha + "--x.tar.gz/child",
		sha + "--x.tar.gz",
		"downloads/../" + sha + "--x.tar.gz",
	} {
		report := native.Report{
			SchemaVersion:  native.SchemaVersion,
			AdapterID:      native.HomebrewAdapterID,
			AdapterVersion: native.HomebrewAdapterVersion,
			Product:        native.HomebrewProduct,
			State:          native.StateDetected,
			Inventory: &native.CacheInventory{
				Root:          root,
				CanonicalRoot: root,
				Device:        1,
				Inode:         2,
				State:         native.StateDetected,
				Targets: []native.CacheTarget{{
					RelativePath: relative, FileType: "regular", Device: 1, Inode: 3,
					ParentDevice: 1, ParentInode: 4, LinkCount: 1, Size: 1, Allocated: 512,
				}},
				Directories: []native.CacheDirectory{{RelativePath: "downloads", Device: 1, Inode: 4}},
			},
		}
		if _, err := BuildHomebrew(time.Now(), report, time.Hour); err == nil {
			t.Fatalf("unsafe path accepted: %s", relative)
		}
	}
}

func TestBuildHomebrewRequiresInventoryAndInactivity(t *testing.T) {
	root := t.TempDir()
	base := native.Report{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.HomebrewAdapterID,
		AdapterVersion: native.HomebrewAdapterVersion,
		Product:        native.HomebrewProduct,
		State:          native.StateDetected,
	}
	if _, err := BuildHomebrew(time.Now(), base, time.Hour); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("missing inventory error = %v", err)
	}
	base.Inventory = &native.CacheInventory{
		Root: root, CanonicalRoot: root, Device: 1, Inode: 2,
		State: native.StateDetected, ActiveTransactions: true,
	}
	if _, err := BuildHomebrew(time.Now(), base, time.Hour); !errors.Is(err, ErrPlanInvalid) {
		t.Fatalf("active transactions error = %v", err)
	}
	base.Inventory.ActiveTransactions = false
	if _, err := BuildHomebrew(time.Now(), base, time.Hour); !errors.Is(err, ErrNoEligibleTargets) {
		t.Fatalf("empty inventory error = %v", err)
	}
}

func TestHomebrewBuildAcceptsLargeInventory(t *testing.T) {
	if testing.Short() {
		t.Skip("large plan")
	}
	const total = 10000
	cache := t.TempDir()
	sha := strings.Repeat("a", 64)
	targets := make([]native.CacheTarget, total)
	for index := range targets {
		targets[index] = native.CacheTarget{
			RelativePath: fmt.Sprintf("downloads/%s--pkg-%d.tar.gz", sha, index),
			FileType:     "regular", Device: 1, Inode: uint64(index + 3),
			ParentDevice: 1, ParentInode: 2, LinkCount: 1, Size: 1024,
			Allocated: 1024, ModTimeUnixNano: 1700000000000000000,
		}
	}
	report := native.Report{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.HomebrewAdapterID,
		AdapterVersion: native.HomebrewAdapterVersion,
		Product:        native.HomebrewProduct,
		State:          native.StateDetected,
		Inventory: &native.CacheInventory{
			Root: cache, CanonicalRoot: cache, Device: 1, Inode: 2, State: native.StateDetected,
			Targets: targets, Directories: []native.CacheDirectory{{RelativePath: "downloads", Device: 1, Inode: 2}},
		},
	}
	p, err := BuildHomebrew(time.Now(), report, time.Hour)
	if err != nil {
		t.Fatalf("build large homebrew plan: %v", err)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(p.Targets) != total {
		t.Fatalf("targets = %d", len(p.Targets))
	}
	store := Store{Dir: filepath.Join(t.TempDir(), "plans")}
	if _, err := store.Save(p); err != nil {
		t.Fatalf("persist large homebrew plan: %v", err)
	}
	if _, err := store.Load(p.PlanID); err != nil {
		t.Fatalf("load large homebrew plan: %v", err)
	}
}

func TestBuildHomebrewRejectsTooManyTargets(t *testing.T) {
	root := t.TempDir()
	sha := strings.Repeat("a", 64)
	targets := make([]native.CacheTarget, MaxHomebrewTargets+1)
	for index := range targets {
		targets[index] = native.CacheTarget{
			RelativePath: fmt.Sprintf("downloads/%s--pkg-%d.tar.gz", sha, index),
			FileType:     "regular", Device: 1, Inode: uint64(index + 3),
			ParentDevice: 1, ParentInode: 2, LinkCount: 1, Size: 1, Allocated: 512,
		}
	}
	report := native.Report{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.HomebrewAdapterID,
		AdapterVersion: native.HomebrewAdapterVersion,
		Product:        native.HomebrewProduct,
		State:          native.StateDetected,
		Inventory: &native.CacheInventory{
			Root: root, CanonicalRoot: root, Device: 1, Inode: 2, State: native.StateDetected,
			Targets: targets, Directories: []native.CacheDirectory{{RelativePath: "downloads", Device: 1, Inode: 2}},
		},
	}
	if _, err := BuildHomebrew(time.Now(), report, time.Hour); !errors.Is(err, ErrPlanLimit) {
		t.Fatalf("too many targets error = %v", err)
	}
}
