package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

var runNativeProposals = func(cmd *cobra.Command, jsonOutput bool) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	report := native.NewHomebrewAdapter(native.Options{}).Scan(ctx)
	out := cmd.OutOrStdout()
	if jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	fmt.Fprintln(out, "Native cleanup proposals (read-only; execution disabled)")
	fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Native preview: %s (%s)\n", report.Preview.State, report.Preview.Reason)
	for _, installation := range report.Installations {
		fmt.Fprintf(out, "Installation: %s version=%s state=%s cache=%s\n",
			installation.Prefix, installation.Version, installation.State, installation.CacheState)
		fmt.Fprintf(out, "  executable=%s architecture=%s cellar=%s\n",
			installation.Executable, installation.Architecture.Architecture, installation.Cellar)
		fmt.Fprintf(out, "  cache_root=%s canonical=%s\n", installation.CacheRoot, installation.CacheCanonicalRoot)
		if installation.ActiveTransactions {
			fmt.Fprintln(out, "  active_transactions=true")
		}
		for _, blocker := range installation.Blockers {
			fmt.Fprintln(out, "  blocker:", blocker)
		}
	}
	executable := 0
	for _, proposal := range report.Proposals {
		if proposal.ExecutionAllowed {
			executable++
		}
		fmt.Fprintf(out, "  %s [%s/%s] %s allocated=%d", proposal.CandidateID, proposal.Risk, proposal.OperationType, proposal.Target.RelativePath, proposal.ObservedAllocatedBytes)
		if proposal.Reclaim.State == "estimated" {
			fmt.Fprintf(out, " reclaim=%s..%s", byteValue(proposal.Reclaim.MinBytes), byteValue(proposal.Reclaim.MaxBytes))
		} else {
			fmt.Fprintf(out, " reclaim=%s", proposal.Reclaim.State)
		}
		fmt.Fprintf(out, " execution_allowed=%t\n", proposal.ExecutionAllowed)
		fmt.Fprintln(out, "    basis:", proposal.Reclaim.Basis)
		if proposal.BlockedReason != "" {
			fmt.Fprintln(out, "    blocked:", proposal.BlockedReason)
		}
	}
	for _, object := range report.UnknownObjects {
		fmt.Fprintf(out, "  unknown [%s] %s: %s\n", object.Kind, object.RelativePath, object.Reason)
	}
	for _, root := range report.ProtectedRoots {
		fmt.Fprintln(out, "Protected (never scanned as cache):", root)
	}
	for _, blocker := range report.Blockers {
		fmt.Fprintln(out, "Blocker:", blocker)
	}
	fmt.Fprintf(out, "Proposals: %d; executable: %d; deletion performed: false\n", len(report.Proposals), executable)
	return nil
}
