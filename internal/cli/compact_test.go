package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
	"github.com/tiroq/macdiag/internal/app/cleanup/plan"
)

func largeExecutionReport(total int) plan.Report {
	started := time.Unix(1700000000, 0).UTC()
	report := plan.Report{
		SchemaVersion:         plan.ReportSchemaVersion,
		PlanID:                "plan-0123456789abcdef",
		PlanDigest:            strings.Repeat("a", 64),
		PlanExpiresAt:         started.Add(15 * time.Minute),
		Product:               "chrome",
		AdapterID:             "chrome",
		AdapterVersion:        "1",
		PolicyVersion:         plan.ChromePolicyVersion,
		Status:                "partial",
		StartedAt:             started,
		FinishedAt:            started.Add(2 * time.Second),
		Planned:               total,
		PlannedAllocatedBytes: uint64(total) * 512,
		Operations:            make([]plan.Operation, total),
	}
	for index := range total {
		report.Operations[index] = plan.Operation{
			RelativePath: fmt.Sprintf("Default/Cache/Cache_Data/%016x_0", index),
			Status:       "executed",
			Allocated:    512,
		}
	}
	report.Executed = total - 2
	report.Skipped = 1
	report.Failed = 1
	report.Operations[total-2].Status = "skipped"
	report.Operations[total-2].Reason = "identity changed after preflight: target inode changed"
	report.Operations[total-1].Status = "failed"
	report.Operations[total-1].Reason = "remove " + report.Operations[total-1].RelativePath + ": permission denied"
	report.Partial = true
	return report
}

func TestCompactExecutionReportIsBounded(t *testing.T) {
	report := largeExecutionReport(150000)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printApplyReport(cmd, cleanFlags{}, report, "/state/reports/report.json", nil)
	text := out.String()
	if lines := strings.Count(text, "\n"); lines > 40 {
		t.Fatalf("compact report printed %d lines", lines)
	}
	for _, want := range []string{
		"Cleanup execution plan-0123456789abcdef: partial",
		"Sample (10 of 150000",
		"Failure reasons:",
		"1 x identity changed after preflight: target inode changed",
		"1 x remove <path>: permission denied",
		"Actual free-space delta: unknown",
		"Execution report: /state/reports/report.json",
		"duration: 2s",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("compact report missing %q:\n%s", want, text)
		}
	}
}

func TestVerboseExecutionReportIncludesEveryOperation(t *testing.T) {
	report := largeExecutionReport(150000)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printApplyReport(cmd, cleanFlags{Verbose: true}, report, "/state/reports/report.json", nil)
	if lines := strings.Count(out.String(), "\n"); lines < 150000 {
		t.Fatalf("verbose report printed %d lines", lines)
	}
	if !strings.Contains(out.String(), "failed Default/Cache/Cache_Data/00000000000249ef_0") {
		t.Fatal("verbose report omitted the last operation")
	}
}

func TestExecutionReportJSONIsValidAndComplete(t *testing.T) {
	report := largeExecutionReport(150000)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printApplyReport(cmd, cleanFlags{JSON: true}, report, "/state/reports/report.json", nil)
	if !json.Valid(out.Bytes()) {
		t.Fatal("JSON output is not valid JSON")
	}
	var decoded applyOutput
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Operations) != 150000 || decoded.ReportPath != "/state/reports/report.json" || decoded.Status != "partial" {
		t.Fatalf("JSON report lost fields: %d operations, path %q, status %q",
			len(decoded.Operations), decoded.ReportPath, decoded.Status)
	}
}

func TestCompactPlanIsBounded(t *testing.T) {
	p := plan.Plan{
		PlanID:              "plan-0123456789abcdef",
		Product:             "chrome",
		AdapterID:           "chrome",
		AdapterVersion:      "1",
		PolicyVersion:       plan.ChromePolicyVersion,
		SchemaVersion:       plan.SchemaVersion,
		CreatedAt:           time.Unix(1700000000, 0).UTC(),
		ExpiresAt:           time.Unix(1700000900, 0).UTC(),
		CacheCanonicalRoot:  "/tmp/cache",
		EstimatedReclaimMax: 150000 * 512,
		ReclaimBasis:        "test basis",
		Targets:             make([]plan.Target, 150000),
	}
	for index := range p.Targets {
		p.Targets[index] = plan.Target{RelativePath: fmt.Sprintf("Default/Cache/Cache_Data/%016x_0", index), Allocated: 512}
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := printPlan(cmd, cleanFlags{}, p, "/state/plans/plan.json"); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(out.String(), "\n"); lines > 30 {
		t.Fatalf("compact plan printed %d lines", lines)
	}
	if !strings.Contains(out.String(), "Sample (10 of 150000") || !strings.Contains(out.String(), "Plan saved: /state/plans/plan.json") {
		t.Fatalf("compact plan missing bounded sample or location:\n%s", out.String())
	}

	out.Reset()
	if err := printPlan(cmd, cleanFlags{Verbose: true}, p, "/state/plans/plan.json"); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(out.String(), "\n"); lines < 150000 {
		t.Fatalf("verbose plan printed %d lines", lines)
	}
}

func TestRunCleanupApplyJSONRejectedOnMissingPlan(t *testing.T) {
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	err := runCleanupApply(cmd, cleanFlags{Apply: "plan-0123456789abcdef", JSON: true})
	if err == nil {
		t.Fatal("missing plan must fail")
	}
	if !json.Valid(out.Bytes()) {
		t.Fatalf("stdout is not valid JSON:\n%s", out.String())
	}
	var decoded applyOutput
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != "rejected" || len(decoded.Preflight) == 0 || decoded.ReportPath == "" {
		t.Fatalf("rejected JSON report: %+v", decoded)
	}
	if _, err := os.Stat(decoded.ReportPath); err != nil {
		t.Fatalf("rejected attempt was not persisted: %v", err)
	}
}

func TestRunCleanupApplyJSONRejectedOnMissingConfirmation(t *testing.T) {
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	cache := t.TempDir()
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
		Targets: []native.CacheTarget{{
			RelativePath: "Default/Cache/Cache_Data/0000000000000001_0", FileType: "regular",
			Device: 1, Inode: 3, ParentDevice: 1, ParentInode: 12, LinkCount: 1,
			Size: 1, Allocated: 512, ModTimeUnixNano: 1,
		}},
	}
	p, err := plan.BuildChrome(time.Now(), report, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	store, err := plan.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(p); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	if err := runCleanupApply(cmd, cleanFlags{Apply: p.PlanID, JSON: true}); err == nil {
		t.Fatal("missing confirmation must fail")
	}
	if !json.Valid(out.Bytes()) {
		t.Fatalf("stdout is not valid JSON:\n%s", out.String())
	}
	var decoded applyOutput
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != "rejected" || decoded.ReportPath == "" {
		t.Fatalf("rejected JSON report: %+v", decoded)
	}
	if len(decoded.Operations) != 0 {
		t.Fatalf("rejected execution must not report operations: %d", len(decoded.Operations))
	}
}

func TestRunCleanupApplyPersistenceFailureIsExplicit(t *testing.T) {
	base := t.TempDir()
	blocked := filepath.Join(base, "state")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MACDIAG_STATE_DIR", blocked)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := runCleanupApply(cmd, cleanFlags{Apply: "plan-0123456789abcdef", JSON: true}); err == nil {
		t.Fatal("unwritable state must fail")
	}
	var decoded applyOutput
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\n%s", err, out.String())
	}
	if decoded.ReportError == "" {
		t.Fatalf("persistence failure was not reported: %+v", decoded)
	}
}

func TestRunCleanupApplyNonJSONRejectedWritesReport(t *testing.T) {
	state := t.TempDir()
	t.Setenv("MACDIAG_STATE_DIR", state)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	if err := runCleanupApply(cmd, cleanFlags{Apply: "plan-0123456789abcdef"}); err == nil {
		t.Fatal("missing plan must fail")
	}
	text := out.String()
	if !strings.Contains(text, "Cleanup execution plan-0123456789abcdef: rejected") ||
		!strings.Contains(text, "Execution report: ") {
		t.Fatalf("rejected output missing status or report path:\n%s", text)
	}
}

func TestFailureReasonGroupsAreCapped(t *testing.T) {
	report := largeExecutionReport(25)
	for index := range 25 {
		report.Operations[index].Status = "skipped"
		report.Operations[index].Reason = fmt.Sprintf("unique reason %d", index)
	}
	report.Executed = 0
	report.Skipped = 25
	report.Failed = 0
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printApplyReport(cmd, cleanFlags{}, report, "", nil)
	text := out.String()
	if lines := strings.Count(text, "\n"); lines > 45 {
		t.Fatalf("capped report printed %d lines", lines)
	}
	if !strings.Contains(text, "... 5 more reason groups") {
		t.Fatalf("reason groups were not capped:\n%s", text)
	}
}

func TestPrintSampleFormatsOnlyTheBound(t *testing.T) {
	calls := 0
	var out bytes.Buffer
	printSample(&out, 150000, func(int) string { calls++; return "x" })
	if calls != sampleLimit {
		t.Fatalf("formatted %d samples, want %d", calls, sampleLimit)
	}
	if !strings.Contains(out.String(), "... 149990 more") {
		t.Fatalf("missing omission note:\n%s", out.String())
	}
}

func TestVerbosePlanKeepsTargetIdentity(t *testing.T) {
	p := plan.Plan{
		PlanID:              "plan-0123456789abcdef",
		Product:             "chrome",
		AdapterID:           "chrome",
		AdapterVersion:      "1",
		PolicyVersion:       plan.ChromePolicyVersion,
		SchemaVersion:       plan.SchemaVersion,
		CreatedAt:           time.Unix(1700000000, 0).UTC(),
		ExpiresAt:           time.Unix(1700000900, 0).UTC(),
		CacheCanonicalRoot:  "/tmp/cache",
		EstimatedReclaimMax: 512,
		Targets: []plan.Target{{
			RelativePath: "Default/Cache/Cache_Data/0000000000000001_0",
			Allocated:    512, Inode: 42, ModTimeUnixNano: 1700000000000000000,
		}},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := printPlan(cmd, cleanFlags{Verbose: true}, p, "/state/plans/plan.json"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "inode=42") || !strings.Contains(out.String(), "mtime=1700000000000000000") {
		t.Fatalf("verbose plan lost target identity:\n%s", out.String())
	}
}

func TestRejectedJSONOmitsZeroPlanTimes(t *testing.T) {
	data, err := json.Marshal(rejectedReport("plan-0123456789abcdef", fmt.Errorf("gone")))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "plan_created_at") || strings.Contains(string(data), "0001-01-01") {
		t.Fatalf("zero plan timestamps leaked into rejected report: %s", data)
	}
}

func TestNoEligibleVerboseShowsEveryUnknown(t *testing.T) {
	report := detectedEmptyReport(t.TempDir())
	for index := range 15 {
		report.UnknownObjects = append(report.UnknownObjects, native.UnknownObject{
			RelativePath: fmt.Sprintf("unknown-%02d", index), Kind: "metadata", Reason: "preserved",
		})
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printNoEligibleTargets(cmd, cleanFlags{Verbose: true}, report)
	if strings.Count(out.String(), "unknown [") != 15 || strings.Contains(out.String(), "more") {
		t.Fatalf("verbose no-eligible output truncated unknowns:\n%s", out.String())
	}

	out.Reset()
	printNoEligibleTargets(cmd, cleanFlags{}, report)
	if !strings.Contains(out.String(), "Sample (10 of 15") || !strings.Contains(out.String(), "... 5 more") {
		t.Fatalf("compact no-eligible output is not a bounded sample:\n%s", out.String())
	}
}

func TestVSCodeProposalOutputIsBounded(t *testing.T) {
	report := native.VSCodeReport{
		SchemaVersion:  native.SchemaVersion,
		AdapterID:      native.VSCodeAdapterID,
		AdapterVersion: native.VSCodeAdapterVersion,
		Product:        native.VSCodeProduct,
		State:          native.StateDetected,
		AppInstalled:   true,
		AppVersion:     "1.150.0",
		CanonicalRoot:  "/Users/test/Library/Application Support/Code",
		PreservedScope: []string{"User settings, keybindings and snippets"},
		Targets:        make([]native.CacheTarget, 15),
	}
	for index := range report.Targets {
		report.Targets[index] = native.CacheTarget{
			RelativePath: fmt.Sprintf("CachedData/%040x/chrome/js/%016x_0", index, index),
			Allocated:    1024,
		}
	}
	var out bytes.Buffer
	printVSCodeProposals(&out, report, false)
	text := out.String()
	if lines := strings.Count(text, "\n"); lines > 25 {
		t.Fatalf("compact vscode proposals printed %d lines:\n%s", lines, text)
	}
	if !strings.Contains(text, "Sample (10 of 15") || !strings.Contains(text, "conditional reclaim") {
		t.Fatalf("compact vscode summary missing bounds:\n%s", text)
	}

	out.Reset()
	printVSCodeProposals(&out, report, true)
	if lines := strings.Count(out.String(), "\n"); lines < 15 {
		t.Fatalf("verbose vscode proposals printed %d lines", lines)
	}
	if !strings.Contains(out.String(), "Preserved: User settings") {
		t.Fatalf("verbose vscode proposals lost preserved scope:\n%s", out.String())
	}
}
