package plan

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

// TestChromeApplyScalesToLargeCache guards the executor's cost model with a
// realistic disposable fixture: one generated cache leaf holding tens of
// thousands of entries, which is the shape of a long-lived Chrome profile.
// Per-target cost must stay flat as the leaf grows; the previous implementation
// re-read the whole leaf before every unlink and would be quadratic here.
func TestChromeApplyScalesToLargeCache(t *testing.T) {
	if testing.Short() {
		t.Skip("large fixture")
	}
	const small = 2000
	const large = 20000

	smallCost := timePerTarget(t, small)
	largeCost := timePerTarget(t, large)
	t.Logf("per-target apply cost: %d entries=%s, %d entries=%s", small, smallCost, large, largeCost)

	if largeCost > 4*smallCost+50*time.Microsecond {
		t.Fatalf("per-target cost grew with leaf size (%s -> %s); directory revalidation is not batched", smallCost, largeCost)
	}
}

// timePerTarget plans and applies one disposable Chrome cache of n entries and
// reports the apply duration per target.
func timePerTarget(t *testing.T, n int) time.Duration {
	t.Helper()
	home := t.TempDir()
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(resolved, "Library", "Caches", "Google", "Chrome")
	leaf := filepath.Join(cache, "Default", "Cache", "Cache_Data")
	code := filepath.Join(cache, "Default", "Code Cache", "js")
	for _, dir := range []string{leaf, code} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for index := range n {
		name := fmt.Sprintf("%016x_0", index)
		if err := os.WriteFile(filepath.Join(leaf, name), make([]byte, 512), 0o644); err != nil {
			t.Fatal(err)
		}
		if index%10 == 0 {
			if err := os.WriteFile(filepath.Join(code, fmt.Sprintf("%016x_0", index)), make([]byte, 512), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := &chromeCacheFixture{home: resolved, store: Store{Dir: filepath.Join(resolved, "plans")}}
	f.cache = cache
	f.report = native.NewChromeAdapter(native.ChromeOptions{
		Home:      resolved,
		Processes: func(context.Context) ([]native.ChromeProcess, error) { return nil, nil },
	}).Scan(context.Background())
	p, err := BuildChrome(time.Now(), f.report, time.Hour)
	if err != nil {
		t.Fatalf("build chrome plan: %v", err)
	}
	if p.EstimatedReclaimMax == 0 {
		t.Fatal("reclaim estimate must not be zero")
	}
	// The pip target cap must not apply to a Chrome plan: a real profile
	// exceeds it.
	if n > MaxTargets && len(p.Targets) <= MaxTargets {
		t.Fatalf("fixture built only %d targets", len(p.Targets))
	}
	if n > MaxTargets {
		if err := p.ValidateFormat(); err != nil {
			t.Fatalf("large chrome plan rejected: %v", err)
		}
	}
	if _, err := f.store.Save(p); err != nil {
		t.Fatalf("save chrome plan: %v", err)
	}
	loaded, err := f.store.Load(p.PlanID)
	if err != nil {
		t.Fatalf("load chrome plan: %v", err)
	}
	f.plan = loaded
	f.now = loaded.CreatedAt.Add(time.Minute)
	opts := f.options()

	started := time.Now()
	report, err := Apply(context.Background(), loaded, opts)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("apply %d entries: %v (%+v)", n, err, report.Preflight)
	}
	if report.Executed != len(loaded.Targets) || report.Partial {
		t.Fatalf("execution report: executed=%d planned=%d partial=%t", report.Executed, report.Planned, report.Partial)
	}
	remaining, err := os.ReadDir(leaf)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("%d entries survived execution", len(remaining))
	}
	return elapsed / time.Duration(len(loaded.Targets))
}
