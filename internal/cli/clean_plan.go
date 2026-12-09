package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
	"github.com/tiroq/macdiag/internal/app/cleanup/plan"
)

// runCleanupPlan scans pip, builds a bounded plan and persists it. Discovery
// and planning never delete files.
var runCleanupPlan = func(cmd *cobra.Command, f cleanFlags) error {
	if f.Product != native.PipAdapterID {
		return fmt.Errorf("%w: product %q; only pip planning is implemented", plan.ErrPlanProduct, f.Product)
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	report := native.NewPipAdapter(native.PipOptions{}).Scan(ctx)
	p, err := plan.Build(time.Now(), report, plan.DefaultTTL)
	if err != nil {
		return err
	}
	store, err := plan.OpenStore()
	if err != nil {
		return err
	}
	path, err := store.Save(p)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if f.JSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(p)
	}
	fmt.Fprintf(out, "Cleanup plan %s\n", p.PlanID)
	fmt.Fprintf(out, "Product: %s (adapter %s v%s, policy %s, schema %d)\n",
		p.Product, p.AdapterID, p.AdapterVersion, p.PolicyVersion, p.SchemaVersion)
	fmt.Fprintf(out, "Created: %s; expires: %s\n", p.CreatedAt.Format(time.RFC3339), p.ExpiresAt.Format(time.RFC3339))
	fmt.Fprintf(out, "Cache root: %s (device=%d inode=%d)\n", p.CacheCanonicalRoot, p.CacheDevice, p.CacheInode)
	fmt.Fprintf(out, "Targets: %d; blocked: %d\n", len(p.Targets), len(p.Blocked))
	for _, target := range p.Targets {
		fmt.Fprintf(out, "  remove %s allocated=%d inode=%d mtime=%d\n",
			target.RelativePath, target.Allocated, target.Inode, target.ModTimeUnixNano)
	}
	for _, blocked := range p.Blocked {
		fmt.Fprintf(out, "  blocked %s: %s\n", blocked.RelativePath, blocked.Reason)
	}
	fmt.Fprintf(out, "Conditional reclaim: 0..%d bytes\n", p.EstimatedReclaimMax)
	fmt.Fprintf(out, "Basis: %s\n", p.ReclaimBasis)
	fmt.Fprintf(out, "Saved: %s\n", path)
	fmt.Fprintf(out, "Apply with: macdiag clean --apply %s --confirm %s\n", p.PlanID, p.PlanID)
	return nil
}

// runCleanupApply loads a persisted plan and executes it after revalidation.
var runCleanupApply = func(cmd *cobra.Command, f cleanFlags) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 120*time.Second)
	defer cancel()
	store, err := plan.OpenStore()
	if err != nil {
		return err
	}
	p, err := store.Load(f.Apply)
	if err != nil {
		return err
	}
	report, applyErr := plan.Apply(ctx, p, plan.Options{
		Confirm: f.Confirm,
		Input:   cmd.InOrStdin(),
		Output:  cmd.OutOrStdout(),
		Store:   &store,
	})
	printApplyReport(cmd, report)
	return applyErr
}

func printApplyReport(cmd *cobra.Command, report plan.Report) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Cleanup execution %s: %s\n", report.PlanID, report.Status)
	fmt.Fprintf(out, "Product: %s (adapter %s v%s, policy %s)\n", report.Product, report.AdapterID, report.AdapterVersion, report.PolicyVersion)
	fmt.Fprintf(out, "Started: %s; finished: %s\n", report.StartedAt.Format(time.RFC3339), report.FinishedAt.Format(time.RFC3339))
	fmt.Fprintf(out, "Planned: %d; executed: %d; skipped: %d; failed: %d; partial: %t\n",
		report.Planned, report.Executed, report.Skipped, report.Failed, report.Partial)
	for _, operation := range report.Operations {
		fmt.Fprintf(out, "  %s %s", operation.Status, operation.RelativePath)
		if operation.Reason != "" {
			fmt.Fprintf(out, " (%s)", operation.Reason)
		}
		fmt.Fprintln(out)
	}
	for _, blocked := range report.Blocked {
		fmt.Fprintf(out, "  blocked %s: %s\n", blocked.RelativePath, blocked.Reason)
	}
	for _, preflight := range report.Preflight {
		fmt.Fprintln(out, "Preflight:", preflight)
	}
	fmt.Fprintf(out, "Observed allocation of removed targets: %d bytes\n", report.ObservedAllocatedBytes)
	fmt.Fprintf(out, "Free space before: %s; after: %s\n", byteValue(report.FreeBytesBefore), byteValue(report.FreeBytesAfter))
	if report.FreeSpaceDelta != nil {
		fmt.Fprintf(out, "Actual free-space delta: %+d bytes\n", *report.FreeSpaceDelta)
	} else {
		fmt.Fprintln(out, "Actual free-space delta: unknown")
	}
	fmt.Fprintln(out, "Deleted file sizes are not equated with reclaimed space.")
}
