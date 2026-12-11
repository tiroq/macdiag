package plan

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

// TestBuildAndPersistPlanWith150kTargets exercises the bounded plan contract at
// the size a long-lived Chrome profile can reach.
func TestBuildAndPersistPlanWith150kTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("large plan")
	}
	const total = 150000
	cache := filepath.Join(t.TempDir(), "chrome-cache")
	report := native.ChromeReport{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.ChromeAdapterID,
		AdapterVersion: native.ChromeAdapterVersion,
		Product:        native.ChromeProduct,
		State:          native.StateDetected,
		CacheRoot:      cache,
		CanonicalRoot:  cache,
		CacheDevice:    1,
		CacheInode:     2,
		Directories: []native.CacheDirectory{
			{RelativePath: "Default", Device: 1, Inode: 10},
			{RelativePath: "Default/Cache", Device: 1, Inode: 11},
			{RelativePath: "Default/Cache/Cache_Data", Device: 1, Inode: 12},
		},
		Targets: make([]native.CacheTarget, total),
	}
	for index := range total {
		report.Targets[index] = native.CacheTarget{
			RelativePath:    fmt.Sprintf("Default/Cache/Cache_Data/%016x_0", index),
			FileType:        "regular",
			Device:          1,
			Inode:           uint64(1000 + index),
			ParentDevice:    1,
			ParentInode:     12,
			LinkCount:       1,
			Size:            512,
			Allocated:       512,
			ModTimeUnixNano: 1700000000000000000,
		}
	}
	p, err := BuildChrome(time.Now(), report, time.Hour)
	if err != nil {
		t.Fatalf("build 150k plan: %v", err)
	}
	if len(p.Targets) != total || p.EstimatedReclaimMax != total*512 {
		t.Fatalf("plan lost targets: %d, reclaim %d", len(p.Targets), p.EstimatedReclaimMax)
	}
	if err := p.ValidateFormat(); err != nil {
		t.Fatalf("validate 150k plan: %v", err)
	}
	store := Store{Dir: filepath.Join(t.TempDir(), "plans")}
	path, err := store.Save(p)
	if err != nil {
		t.Fatalf("save 150k plan: %v", err)
	}
	loaded, err := store.Load(p.PlanID)
	if err != nil {
		t.Fatalf("load 150k plan: %v", err)
	}
	if len(loaded.Targets) != total || loaded.Digest != p.Digest {
		t.Fatalf("loaded plan differs: %d targets, digest %s", len(loaded.Targets), loaded.Digest)
	}
	t.Logf("150k plan persisted at %s", path)
}
