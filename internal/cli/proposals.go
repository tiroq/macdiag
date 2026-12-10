package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

// runNativeProposals runs the read-only adapter for the selected product.
// Homebrew remains the default for CLI compatibility.
var runNativeProposals = func(cmd *cobra.Command, product string, jsonOutput bool) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	out := cmd.OutOrStdout()

	switch product {
	case "", "homebrew":
		report := native.NewHomebrewAdapter(native.Options{}).Scan(ctx)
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

	case native.PipAdapterID:
		report := native.NewPipAdapter(native.PipOptions{}).Scan(ctx)
		if jsonOutput {
			encoder := json.NewEncoder(out)
			encoder.SetIndent("", "  ")
			return encoder.Encode(report)
		}
		fmt.Fprintln(out, "Pip wheel-cache proposals (read-only; execution requires clean --plan --product pip)")
		fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
		for _, interpreter := range report.Interpreters {
			fmt.Fprintf(out, "Interpreter: %s pip=%s python=%s state=%s\n",
				interpreter.Executable, interpreter.PipVersion, interpreter.PythonVersion, interpreter.State)
			fmt.Fprintf(out, "  prefix=%s cache=%s\n", interpreter.Prefix, interpreter.CacheRoot)
			for _, blocker := range interpreter.Blockers {
				fmt.Fprintln(out, "  blocker:", blocker)
			}
		}
		fmt.Fprintf(out, "Cache root: %s\n", report.CacheCanonicalRoot)
		fmt.Fprintf(out, "Wheel cache: %s\n", report.WheelRoot)
		if report.HTTPCacheRoot != "" {
			fmt.Fprintln(out, "HTTP cache preserved (not inventoried):", report.HTTPCacheRoot)
		}
		if report.ActiveTransactions {
			fmt.Fprintln(out, "Active transactions: true")
		}
		var planned uint64
		for _, target := range report.Targets {
			planned += target.Allocated
			fmt.Fprintf(out, "  remove %s allocated=%d\n", target.RelativePath, target.Allocated)
		}
		for _, blocked := range report.Blocked {
			fmt.Fprintf(out, "  blocked %s: %s\n", blocked.RelativePath, blocked.Reason)
		}
		for _, object := range report.UnknownObjects {
			fmt.Fprintf(out, "  unknown [%s] %s: %s\n", object.Kind, object.RelativePath, object.Reason)
		}
		for _, root := range report.ProtectedRoots {
			fmt.Fprintln(out, "Protected (never scanned):", root)
		}
		for _, blocker := range report.Blockers {
			fmt.Fprintln(out, "Blocker:", blocker)
		}
		fmt.Fprintf(out, "Targets: %d; blocked: %d; conditional upper reclaim: %d bytes; deletion performed: false\n",
			len(report.Targets), len(report.Blocked), planned)
		if report.State == native.StateDetected && len(report.Targets) == 0 {
			fmt.Fprintln(out, "Status: no_eligible_targets (verified wheel inventory is empty)")
		}
		return nil

	case native.ChromeAdapterID:
		report := native.NewChromeAdapter(native.ChromeOptions{}).Scan(ctx)
		if jsonOutput {
			encoder := json.NewEncoder(out)
			encoder.SetIndent("", "  ")
			return encoder.Encode(report)
		}
		fmt.Fprintln(out, "Chrome generated-cache proposals (read-only; execution requires clean --plan --product chrome)")
		fmt.Fprintf(out, "Adapter: %s v%s state=%s\n", report.AdapterID, report.AdapterVersion, report.State)
		fmt.Fprintf(out, "App bundle: %s installed=%t\n", report.AppPath, report.AppInstalled)
		fmt.Fprintf(out, "Cache root: %s\n", report.CanonicalRoot)
		for _, profile := range report.Profiles {
			fmt.Fprintf(out, "Profile: %s cache_dirs=%s targets=%d allocated=%d\n",
				profile.Name, strings.Join(profile.CacheDirectories, ","), profile.Targets, profile.Allocated)
			if len(profile.PreservedEntries) > 0 {
				fmt.Fprintln(out, "  preserved:", strings.Join(profile.PreservedEntries, ", "))
			}
			for _, blocker := range profile.Blockers {
				fmt.Fprintln(out, "  blocker:", blocker)
			}
		}
		var planned uint64
		for _, target := range report.Targets {
			planned += target.Allocated
		}
		fmt.Fprintf(out, "Supported scope: %s\n", strings.Join(report.SupportedScope, "; "))
		fmt.Fprintf(out, "Preserved: %s\n", strings.Join(report.PreservedScope, "; "))
		for _, process := range report.ActiveProcesses {
			fmt.Fprintf(out, "  running pid=%d %s\n", process.PID, process.Command)
		}
		for _, blocked := range report.Blocked {
			fmt.Fprintf(out, "  blocked %s: %s\n", blocked.RelativePath, blocked.Reason)
		}
		for _, object := range report.UnknownObjects {
			fmt.Fprintf(out, "  unknown [%s] %s: %s\n", object.Kind, object.RelativePath, object.Reason)
		}
		for _, root := range report.ProtectedRoots {
			fmt.Fprintln(out, "Protected (never scanned):", root)
		}
		for _, blocker := range report.Blockers {
			fmt.Fprintln(out, "Blocker:", blocker)
		}
		fmt.Fprintf(out, "Targets: %d; blocked: %d; conditional upper reclaim: %d bytes; deletion performed: false\n",
			len(report.Targets), len(report.Blocked), planned)
		if report.BrowserActive {
			fmt.Fprintln(out, "Status: browser_active (quit Google Chrome before planning or applying)")
		} else if report.State == native.StateDetected && len(report.Targets) == 0 {
			fmt.Fprintln(out, "Status: no_eligible_targets (verified generated-cache inventory is empty)")
		}
		return nil

	default:
		return fmt.Errorf("unsupported cleanup product %q: supported products are pip, chrome and homebrew", product)
	}
}
