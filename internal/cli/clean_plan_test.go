package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

func stubPipPlanScan(t *testing.T, report native.PipReport) {
	t.Helper()
	previous := scanPipForPlan
	scanPipForPlan = func(context.Context) native.PipReport { return report }
	t.Cleanup(func() { scanPipForPlan = previous })
}

func detectedEmptyReport(cache string) native.PipReport {
	return native.PipReport{
		SchemaVersion:      native.SchemaVersion,
		GeneratedAt:        time.Unix(1700000000, 0).UTC(),
		AdapterID:          native.PipAdapterID,
		AdapterVersion:     native.PipAdapterVersion,
		Product:            native.PipProduct,
		State:              native.StateDetected,
		CacheRoot:          cache,
		CacheCanonicalRoot: cache,
	}
}

func TestRunCleanupPlanZeroTargetsIsNoOp(t *testing.T) {
	cache := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	if err := os.MkdirAll(filepath.Join(cache, "wheels"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubPipPlanScan(t, detectedEmptyReport(cache))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.PipAdapterID}); err != nil {
		t.Fatalf("empty inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, "Status: no_eligible_targets") {
		t.Fatalf("missing no-op status: %s", text)
	}
	if strings.Contains(text, "Apply with:") {
		t.Fatalf("zero targets must not print an Apply command: %s", text)
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("zero-target plan must not be persisted: %v", err)
	}
}

func TestRunCleanupPlanZeroTargetsJSON(t *testing.T) {
	cache := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubPipPlanScan(t, detectedEmptyReport(cache))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.PipAdapterID, JSON: true}); err != nil {
		t.Fatalf("empty inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, `"status": "no_eligible_targets"`) {
		t.Fatalf("missing status in %s", text)
	}
	if !strings.Contains(text, `"plan_saved": false`) {
		t.Fatalf("missing plan_saved false in %s", text)
	}
}

func TestRunCleanupPlanPartialDiscoveryIsError(t *testing.T) {
	cache := t.TempDir()
	report := detectedEmptyReport(cache)
	report.State = native.StatePartial
	report.Blockers = []string{"entry budget exceeded"}
	stubPipPlanScan(t, report)

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.PipAdapterID}); err == nil {
		t.Fatalf("partial discovery must not be treated as an empty no-op")
	}
	if strings.Contains(output.String(), "no_eligible_targets") {
		t.Fatalf("partial discovery must not report a no-op: %s", output.String())
	}
}

func stubChromePlanScan(t *testing.T, report native.ChromeReport) {
	t.Helper()
	previous := scanChromeForPlan
	scanChromeForPlan = func(context.Context) native.ChromeReport { return report }
	t.Cleanup(func() { scanChromeForPlan = previous })
}

func stubVSCodePlanScan(t *testing.T, report native.VSCodeReport) {
	t.Helper()
	previous := scanVSCodeForPlan
	scanVSCodeForPlan = func(context.Context) native.VSCodeReport { return report }
	t.Cleanup(func() { scanVSCodeForPlan = previous })
}

func detectedVSCodeReport(root string) native.VSCodeReport {
	return native.VSCodeReport{
		SchemaVersion:  native.SchemaVersion,
		GeneratedAt:    time.Unix(1700000000, 0).UTC(),
		AdapterID:      native.VSCodeAdapterID,
		AdapterVersion: native.VSCodeAdapterVersion,
		Product:        native.VSCodeProduct,
		State:          native.StateDetected,
		CacheRoot:      root,
		CanonicalRoot:  root,
		Caches:         []native.VSCodeCache{},
	}
}

func detectedChromeReport(home string) native.ChromeReport {
	return native.ChromeReport{
		SchemaVersion:  native.SchemaVersion,
		GeneratedAt:    time.Unix(1700000000, 0).UTC(),
		AdapterID:      native.ChromeAdapterID,
		AdapterVersion: native.ChromeAdapterVersion,
		Product:        native.ChromeProduct,
		State:          native.StateDetected,
		CanonicalRoot:  home,
		CacheRoot:      home,
	}
}

func TestRunCleanupPlanChromeZeroTargetsIsNoOp(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubChromePlanScan(t, detectedChromeReport(home))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.ChromeAdapterID}); err != nil {
		t.Fatalf("empty chrome inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, "Status: no_eligible_targets") {
		t.Fatalf("missing no-op status: %s", text)
	}
	if strings.Contains(text, "Apply with:") {
		t.Fatalf("zero targets must not print an Apply command: %s", text)
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("zero-target chrome plan must not be persisted: %v", err)
	}
}

func TestRunCleanupPlanChromeActiveBrowserIsRejected(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	report := detectedChromeReport(home)
	report.BrowserActive = true
	report.Blockers = []string{"Google Chrome is running"}
	stubChromePlanScan(t, report)

	cmd := &cobra.Command{}
	cmd.SetOut(&outputBuffer{})
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.ChromeAdapterID}); err == nil {
		t.Fatal("planning while Chrome runs must be rejected")
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("rejected chrome plan must not be persisted: %v", err)
	}
}

type outputBuffer struct{ bytes.Buffer }

func TestRunCleanupPlanVSCodeZeroTargetsIsNoOp(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubVSCodePlanScan(t, detectedVSCodeReport(root))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.VSCodeAdapterID}); err != nil {
		t.Fatalf("empty vscode inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, "Status: no_eligible_targets") {
		t.Fatalf("missing no-op status: %s", text)
	}
	if strings.Contains(text, "Apply with:") {
		t.Fatalf("zero targets must not print an Apply command: %s", text)
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("zero-target vscode plan must not be persisted: %v", err)
	}
}

func stubHomebrewPlanScan(t *testing.T, report native.Report) {
	t.Helper()
	previous := scanHomebrewForPlan
	scanHomebrewForPlan = func(context.Context) native.Report { return report }
	t.Cleanup(func() { scanHomebrewForPlan = previous })
}

func detectedHomebrewReport(root string) native.Report {
	return native.Report{
		SchemaVersion:  native.SchemaVersion,
		GeneratedAt:    time.Unix(1700000000, 0).UTC(),
		AdapterID:      native.HomebrewAdapterID,
		AdapterVersion: native.HomebrewAdapterVersion,
		Product:        native.HomebrewProduct,
		State:          native.StateDetected,
		Installations: []native.Installation{{
			State: native.StateDetected, Prefix: root, CacheState: native.StateDetected, CacheCanonicalRoot: root,
		}},
		Inventory: &native.CacheInventory{
			Root: root, CanonicalRoot: root, Device: 1, Inode: 2, State: native.StateDetected,
			Targets: []native.CacheTarget{}, Directories: []native.CacheDirectory{},
		},
	}
}

func TestRunCleanupPlanHomebrewZeroTargetsIsNoOp(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubHomebrewPlanScan(t, detectedHomebrewReport(root))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.HomebrewAdapterID}); err != nil {
		t.Fatalf("empty homebrew inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, "Status: no_eligible_targets") {
		t.Fatalf("missing no-op status: %s", text)
	}
	if strings.Contains(text, "Apply with:") {
		t.Fatalf("zero targets must not print an Apply command: %s", text)
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("zero-target homebrew plan must not be persisted: %v", err)
	}
}

func TestRunCleanupPlanHomebrewZeroTargetsJSON(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubHomebrewPlanScan(t, detectedHomebrewReport(root))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.HomebrewAdapterID, JSON: true}); err != nil {
		t.Fatalf("empty homebrew inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, `"status": "no_eligible_targets"`) || !strings.Contains(text, `"plan_saved": false`) {
		t.Fatalf("missing no-op JSON: %s", text)
	}
}

func TestRunCleanupPlanHomebrewMultipleRootsIsError(t *testing.T) {
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	report := detectedHomebrewReport(t.TempDir())
	report.Inventory = nil
	report.Blockers = []string{"multiple Homebrew cache roots verified (2); planning requires exactly one"}
	stubHomebrewPlanScan(t, report)

	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.HomebrewAdapterID}); err == nil {
		t.Fatal("multiple cache roots must not produce a plan")
	}
	if _, err := os.Stat(filepath.Join(state, "plans")); !os.IsNotExist(err) {
		t.Fatalf("rejected homebrew plan must not be persisted: %v", err)
	}
}

func TestRunCleanupPlanVSCodeZeroTargetsJSON(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	stubVSCodePlanScan(t, detectedVSCodeReport(root))

	var output bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&output)
	cmd.SetContext(context.Background())
	if err := runCleanupPlan(cmd, cleanFlags{Product: native.VSCodeAdapterID, JSON: true}); err != nil {
		t.Fatalf("empty vscode inventory must be a no-op, got %v", err)
	}
	text := output.String()
	if !strings.Contains(text, `"status": "no_eligible_targets"`) || !strings.Contains(text, `"plan_saved": false`) {
		t.Fatalf("missing no-op JSON: %s", text)
	}
}
