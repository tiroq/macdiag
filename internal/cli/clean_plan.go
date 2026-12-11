package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
	"github.com/tiroq/macdiag/internal/app/cleanup/plan"
)

// scanPipForPlan is the pip planning scan seam; tests replace it.
var scanPipForPlan = func(ctx context.Context) native.PipReport {
	return native.NewPipAdapter(native.PipOptions{}).Scan(ctx)
}

// scanChromeForPlan is the Chrome planning scan seam; tests replace it.
var scanChromeForPlan = func(ctx context.Context) native.ChromeReport {
	return native.NewChromeAdapter(native.ChromeOptions{}).Scan(ctx)
}

// scanVSCodeForPlan is the VS Code planning scan seam; tests replace it.
var scanVSCodeForPlan = func(ctx context.Context) native.VSCodeReport {
	return native.NewVSCodeAdapter(native.VSCodeOptions{}).Scan(ctx)
}

// scanHomebrewForPlan is the Homebrew planning scan seam; tests replace it.
var scanHomebrewForPlan = func(ctx context.Context) native.Report {
	return native.NewHomebrewAdapter(native.Options{}).Scan(ctx)
}

// runCleanupPlan scans one product, builds a bounded plan and persists it.
// Discovery and planning never delete files. A verified inventory with no
// removable file is a no-op: no plan is saved and no Apply command is offered.
var runCleanupPlan = func(cmd *cobra.Command, f cleanFlags) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	var p plan.Plan
	switch f.Product {
	case native.PipAdapterID:
		report := scanPipForPlan(ctx)
		built, err := plan.Build(time.Now(), report, plan.DefaultTTL)
		if errors.Is(err, plan.ErrNoEligibleTargets) {
			printNoEligibleTargets(cmd, f, report)
			return nil
		}
		if err != nil {
			return err
		}
		p = built
	case native.ChromeAdapterID:
		report := scanChromeForPlan(ctx)
		built, err := plan.BuildChrome(time.Now(), report, plan.DefaultTTL)
		if errors.Is(err, plan.ErrNoEligibleTargets) {
			printChromeNoEligibleTargets(cmd, f, report)
			return nil
		}
		if err != nil {
			return err
		}
		p = built
	case native.VSCodeAdapterID:
		report := scanVSCodeForPlan(ctx)
		built, err := plan.BuildVSCode(time.Now(), report, plan.DefaultTTL)
		if errors.Is(err, plan.ErrNoEligibleTargets) {
			printVSCodeNoEligibleTargets(cmd, f, report)
			return nil
		}
		if err != nil {
			return err
		}
		p = built
	case native.HomebrewAdapterID:
		report := scanHomebrewForPlan(ctx)
		built, err := plan.BuildHomebrew(time.Now(), report, plan.DefaultTTL)
		if errors.Is(err, plan.ErrNoEligibleTargets) {
			printHomebrewNoEligibleTargets(cmd, f, report)
			return nil
		}
		if err != nil {
			return err
		}
		p = built
	default:
		return fmt.Errorf("%w: product %q", plan.ErrPlanProduct, f.Product)
	}
	store, err := plan.OpenStore()
	if err != nil {
		return err
	}
	path, err := store.Save(p)
	if err != nil {
		return err
	}
	return printPlan(cmd, f, p, path)
}

func printPlan(cmd *cobra.Command, f cleanFlags, p plan.Plan, path string) error {
	out := cmd.OutOrStdout()
	if f.JSON {
		return encodeJSON(out, p)
	}
	fmt.Fprintf(out, "Cleanup plan %s\n", p.PlanID)
	fmt.Fprintf(out, "Product: %s (adapter %s v%s, policy %s, schema %d)\n",
		p.Product, p.AdapterID, p.AdapterVersion, p.PolicyVersion, p.SchemaVersion)
	fmt.Fprintln(out, "Status: planned from a complete inventory")
	fmt.Fprintf(out, "Created: %s; expires: %s\n", p.CreatedAt.Format(time.RFC3339), p.ExpiresAt.Format(time.RFC3339))
	fmt.Fprintf(out, "Cache root: %s (device=%d inode=%d)\n", p.CacheCanonicalRoot, p.CacheDevice, p.CacheInode)
	fmt.Fprintf(out, "Targets: %d; blocked: %d\n", len(p.Targets), len(p.Blocked))
	fmt.Fprintf(out, "Observed allocation: %d bytes; conditional reclaim: 0..%d bytes\n", p.EstimatedReclaimMax, p.EstimatedReclaimMax)
	fmt.Fprintf(out, "Basis: %s\n", p.ReclaimBasis)
	if f.Verbose {
		for _, target := range p.Targets {
			fmt.Fprintln(out, verboseTargetLine(target))
		}
		for _, blocked := range p.Blocked {
			fmt.Fprintln(out, blockedLine(blocked))
		}
	} else {
		fmt.Fprintln(out, sampleNote(len(p.Targets)))
		printSample(out, len(p.Targets), func(index int) string { return targetLine(p.Targets[index]) })
		if len(p.Blocked) > 0 {
			fmt.Fprintln(out, sampleNote(len(p.Blocked)))
			printSample(out, len(p.Blocked), func(index int) string { return blockedLine(p.Blocked[index]) })
		}
	}
	fmt.Fprintf(out, "Plan saved: %s\n", path)
	fmt.Fprintf(out, "Apply with: macdiag clean --apply %s --confirm %s\n", p.PlanID, p.PlanID)
	if !f.Verbose {
		fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
	}
	return nil
}

// printChromeNoEligibleTargets reports a complete Chrome inventory with
// nothing removable.
func printChromeNoEligibleTargets(cmd *cobra.Command, f cleanFlags, report native.ChromeReport) {
	out := cmd.OutOrStdout()
	if f.JSON {
		_ = encodeJSON(out, struct {
			Status         string       `json:"status"`
			State          native.State `json:"state"`
			CacheRoot      string       `json:"cache_root"`
			Profiles       int          `json:"profiles"`
			Targets        int          `json:"targets"`
			Blocked        int          `json:"blocked"`
			Unknown        int          `json:"unknown_objects"`
			BrowserActive  bool         `json:"browser_active"`
			PlanSaved      bool         `json:"plan_saved"`
			PreservedScope []string     `json:"preserved_scope,omitempty"`
		}{
			Status: "no_eligible_targets", State: report.State,
			CacheRoot: report.CanonicalRoot, Profiles: len(report.Profiles),
			Blocked: len(report.Blocked), Unknown: len(report.UnknownObjects),
			BrowserActive: report.BrowserActive, PreservedScope: report.PreservedScope, PlanSaved: false,
		})
		return
	}
	fmt.Fprintln(out, "Status: no_eligible_targets")
	fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Cache root: %s (profiles: %d)\n", report.CanonicalRoot, len(report.Profiles))
	fmt.Fprintf(out, "Targets: 0; blocked: %d; unknown: %d\n", len(report.Blocked), len(report.UnknownObjects))
	printUnknownObjects(out, f.Verbose, report.UnknownObjects)
	fmt.Fprintln(out, "No cleanup plan was saved and no Apply command is available for an empty plan.")
}

func printUnknownObjects(out io.Writer, verbose bool, objects []native.UnknownObject) {
	if !verbose {
		fmt.Fprintln(out, sampleNote(len(objects)))
		printSample(out, len(objects), func(index int) string {
			object := objects[index]
			return fmt.Sprintf("  unknown [%s] %s: %s", object.Kind, object.RelativePath, object.Reason)
		})
		return
	}
	for _, line := range unknownLines(objects) {
		fmt.Fprintln(out, line)
	}
}

// printVSCodeNoEligibleTargets reports a complete VS Code inventory with
// nothing removable.
func printVSCodeNoEligibleTargets(cmd *cobra.Command, f cleanFlags, report native.VSCodeReport) {
	out := cmd.OutOrStdout()
	if f.JSON {
		_ = encodeJSON(out, struct {
			Status         string               `json:"status"`
			State          native.State         `json:"state"`
			CacheRoot      string               `json:"cache_root"`
			AppVersion     string               `json:"app_version,omitempty"`
			AppActive      bool                 `json:"app_active"`
			Caches         []native.VSCodeCache `json:"caches"`
			Targets        int                  `json:"targets"`
			Blocked        int                  `json:"blocked"`
			Unknown        int                  `json:"unknown_objects"`
			PlanSaved      bool                 `json:"plan_saved"`
			PreservedScope []string             `json:"preserved_scope,omitempty"`
		}{
			Status: "no_eligible_targets", State: report.State, CacheRoot: report.CanonicalRoot,
			AppVersion: report.AppVersion, AppActive: report.AppActive, Caches: report.Caches,
			Blocked: len(report.Blocked), Unknown: len(report.UnknownObjects),
			PreservedScope: report.PreservedScope, PlanSaved: false,
		})
		return
	}
	fmt.Fprintln(out, "Status: no_eligible_targets")
	fmt.Fprintf(out, "Adapter: %s v%s state=%s; app version: %s active=%t\n",
		report.AdapterID, report.AdapterVersion, report.State, report.AppVersion, report.AppActive)
	fmt.Fprintf(out, "User data: %s\n", report.CanonicalRoot)
	for _, cache := range report.Caches {
		fmt.Fprintf(out, "  %s state=%s targets=%d allocated=%d\n", cache.Name, cache.State, cache.Targets, cache.Allocated)
	}
	fmt.Fprintf(out, "Targets: 0; blocked: %d; unknown: %d\n", len(report.Blocked), len(report.UnknownObjects))
	printUnknownObjects(out, f.Verbose, report.UnknownObjects)
	fmt.Fprintln(out, "No cleanup plan was saved and no Apply command is available for an empty plan.")
}

// printHomebrewNoEligibleTargets reports a complete Homebrew inventory with
// nothing removable.
func printHomebrewNoEligibleTargets(cmd *cobra.Command, f cleanFlags, report native.Report) {
	out := cmd.OutOrStdout()
	root := ""
	active := false
	blocked := 0
	if report.Inventory != nil {
		root = report.Inventory.CanonicalRoot
		active = report.Inventory.ActiveTransactions
		blocked = len(report.Inventory.Blocked)
	}
	if f.JSON {
		_ = encodeJSON(out, struct {
			Status             string       `json:"status"`
			State              native.State `json:"state"`
			CacheRoot          string       `json:"cache_root"`
			Installations      int          `json:"installations"`
			Targets            int          `json:"targets"`
			Blocked            int          `json:"blocked"`
			Unknown            int          `json:"unknown_objects"`
			ActiveTransactions bool         `json:"active_transactions"`
			PlanSaved          bool         `json:"plan_saved"`
		}{
			Status: "no_eligible_targets", State: report.State, CacheRoot: root,
			Installations: len(report.Installations), Blocked: blocked,
			Unknown: len(report.UnknownObjects), ActiveTransactions: active, PlanSaved: false,
		})
		return
	}
	fmt.Fprintln(out, "Status: no_eligible_targets")
	fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Cache root: %s\n", root)
	fmt.Fprintf(out, "Installations: %d; targets: 0; blocked: %d; unknown: %d; active transactions: %t\n",
		len(report.Installations), blocked, len(report.UnknownObjects), active)
	printUnknownObjects(out, f.Verbose, report.UnknownObjects)
	fmt.Fprintln(out, "No cleanup plan was saved and no Apply command is available for an empty plan.")
}

func unknownLines(objects []native.UnknownObject) []string {
	lines := make([]string, 0, len(objects))
	for _, object := range objects {
		lines = append(lines, fmt.Sprintf("  unknown [%s] %s: %s", object.Kind, object.RelativePath, object.Reason))
	}
	return lines
}

// printNoEligibleTargets reports a complete inventory with nothing removable.
// It is deliberately distinct from a partial or unsupported scan, which Build
// rejects as an error instead.
func printNoEligibleTargets(cmd *cobra.Command, f cleanFlags, report native.PipReport) {
	out := cmd.OutOrStdout()
	if f.JSON {
		_ = encodeJSON(out, struct {
			Status    string       `json:"status"`
			State     native.State `json:"state"`
			CacheRoot string       `json:"cache_root"`
			WheelRoot string       `json:"wheel_root"`
			Targets   int          `json:"targets"`
			Blocked   int          `json:"blocked"`
			Unknown   int          `json:"unknown_objects"`
			HTTPCache string       `json:"http_cache,omitempty"`
			PlanSaved bool         `json:"plan_saved"`
		}{
			Status: "no_eligible_targets", State: report.State,
			CacheRoot: report.CacheCanonicalRoot, WheelRoot: report.WheelRoot,
			Targets: 0, Blocked: len(report.Blocked), Unknown: len(report.UnknownObjects),
			HTTPCache: report.HTTPCacheRoot, PlanSaved: false,
		})
		return
	}
	fmt.Fprintln(out, "Status: no_eligible_targets")
	fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Cache root: %s\n", report.CacheCanonicalRoot)
	fmt.Fprintf(out, "Wheel cache: %s\n", report.WheelRoot)
	fmt.Fprintf(out, "Targets: 0; blocked: %d; unknown: %d\n", len(report.Blocked), len(report.UnknownObjects))
	printUnknownObjects(out, f.Verbose, report.UnknownObjects)
	fmt.Fprintln(out, "No cleanup plan was saved and no Apply command is available for an empty plan.")
}

// runCleanupApply loads a persisted plan and executes it after revalidation.
var runCleanupApply = func(cmd *cobra.Command, f cleanFlags) error {
	store, err := plan.OpenStore()
	if err != nil {
		return emitApplyFailure(cmd, f, rejectedReport(f.Apply, err), err)
	}
	p, err := store.Load(f.Apply)
	if err != nil {
		return emitApplyFailure(cmd, f, rejectedReport(f.Apply, err), err)
	}
	// The removal budget follows the plan size: a 100k-entry Chrome plan is
	// legitimate and takes tens of seconds, so a flat timeout is not used.
	ctx, cancel := context.WithTimeout(cmd.Context(), plan.ExecutionTimeout(len(p.Targets)))
	defer cancel()
	options := plan.Options{
		Confirm: f.Confirm,
		Input:   cmd.InOrStdin(),
		Output:  cmd.OutOrStdout(),
		Store:   &store,
	}
	if f.JSON {
		// Keep stdout valid JSON: never print an interactive prompt or
		// diagnostic prose there. Confirmation then requires --confirm.
		options.Input = nil
		options.Output = io.Discard
	}
	report, applyErr := plan.Apply(ctx, p, options)
	reportPath, reportErr := persistExecutionReport(report)
	printApplyReport(cmd, f, report, reportPath, reportErr)
	return joinExecutionErrors(applyErr, reportErr)
}

func rejectedReport(planID string, cause error) plan.Report {
	now := time.Now().UTC()
	return plan.Report{
		SchemaVersion: plan.ReportSchemaVersion,
		PlanID:        planID,
		Status:        "rejected",
		StartedAt:     now,
		FinishedAt:    now,
		Operations:    []plan.Operation{},
		Preflight:     []string{cause.Error()},
	}
}

func emitApplyFailure(cmd *cobra.Command, f cleanFlags, report plan.Report, cause error) error {
	path, reportErr := persistExecutionReport(report)
	printApplyReport(cmd, f, report, path, reportErr)
	return joinExecutionErrors(cause, reportErr)
}

func joinExecutionErrors(applyErr, reportErr error) error {
	if reportErr != nil {
		reportErr = fmt.Errorf("execution report persistence failed: %w", reportErr)
	}
	return errors.Join(applyErr, reportErr)
}

func persistExecutionReport(report plan.Report) (string, error) {
	store, err := plan.OpenReportStore()
	if err != nil {
		return "", err
	}
	return store.Write(report)
}

// applyOutput keeps machine-readable stdout a single JSON document while
// reporting where the durable execution evidence was written.
type applyOutput struct {
	plan.Report
	ReportPath  string `json:"report_path,omitempty"`
	ReportError string `json:"report_error,omitempty"`
}

func printApplyReport(cmd *cobra.Command, f cleanFlags, report plan.Report, reportPath string, reportErr error) {
	out := cmd.OutOrStdout()
	if f.JSON {
		payload := applyOutput{Report: report, ReportPath: reportPath}
		if reportErr != nil {
			payload.ReportError = reportErr.Error()
		}
		_ = encodeJSON(out, payload)
		return
	}

	duration := report.FinishedAt.Sub(report.StartedAt)
	fmt.Fprintf(out, "Cleanup execution %s: %s\n", report.PlanID, report.Status)
	fmt.Fprintf(out, "Product: %s (adapter %s v%s, policy %s)\n", report.Product, report.AdapterID, report.AdapterVersion, report.PolicyVersion)
	if !report.PlanExpiresAt.IsZero() {
		fmt.Fprintf(out, "Plan: %s; digest: %s; expires: %s\n", report.PlanID, report.PlanDigest, report.PlanExpiresAt.Format(time.RFC3339))
	}
	fmt.Fprintf(out, "Started: %s; finished: %s; duration: %s\n",
		report.StartedAt.Format(time.RFC3339), report.FinishedAt.Format(time.RFC3339), duration.Round(time.Millisecond))
	fmt.Fprintf(out, "Planned: %d; executed: %d; skipped: %d; failed: %d; partial: %t\n",
		report.Planned, report.Executed, report.Skipped, report.Failed, report.Partial)
	fmt.Fprintf(out, "Observed allocation: %d bytes; conditional reclaim: 0..%d bytes\n",
		report.ObservedAllocatedBytes, report.PlannedAllocatedBytes)
	if report.StopReason != "" {
		fmt.Fprintf(out, "Stopped: %s\n", report.StopReason)
	}
	groups := groupOperationReasons(report.Operations)
	if len(groups) > 0 {
		fmt.Fprintln(out, "Failure reasons:")
		limit := len(groups)
		if limit > failureGroupLimit {
			limit = failureGroupLimit
		}
		for _, group := range groups[:limit] {
			fmt.Fprintf(out, "  %d x %s\n", group.Count, group.Reason)
		}
		if len(groups) > limit {
			fmt.Fprintf(out, "  ... %d more reason groups\n", len(groups)-limit)
		}
	}
	for _, preflight := range report.Preflight {
		fmt.Fprintln(out, "Preflight:", preflight)
	}
	fmt.Fprintf(out, "Free space before: %s; after: %s\n", byteValue(report.FreeBytesBefore), byteValue(report.FreeBytesAfter))
	if report.FreeSpaceDelta != nil {
		fmt.Fprintf(out, "Actual free-space delta: %+d bytes\n", *report.FreeSpaceDelta)
	} else {
		fmt.Fprintln(out, "Actual free-space delta: unknown")
	}
	fmt.Fprintln(out, "Deleted file sizes are not equated with reclaimed space.")
	if reportPath != "" {
		fmt.Fprintf(out, "Execution report: %s\n", reportPath)
	}
	if reportErr != nil {
		fmt.Fprintf(out, "Execution report persistence failed: %s\n", reportErr)
	}

	if f.Verbose {
		printAllLines(out, operationSample(report.Operations))
		for _, blocked := range report.Blocked {
			fmt.Fprintln(out, blockedLine(blocked))
		}
	} else {
		fmt.Fprintf(out, "Blocked operations: %d\n", len(report.Blocked))
		fmt.Fprintln(out, sampleNote(len(report.Operations)))
		printSample(out, len(report.Operations), func(index int) string {
			return operationLine(report.Operations[index])
		})
		fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
	}
}
