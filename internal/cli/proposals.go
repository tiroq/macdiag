package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup/native"
)

// runNativeProposals runs the read-only adapter for the selected product.
// Homebrew remains the default for CLI compatibility.
var runNativeProposals = func(cmd *cobra.Command, product string, jsonOutput, verbose bool) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 90*time.Second)
	defer cancel()
	out := cmd.OutOrStdout()

	switch product {
	case "", "homebrew":
		report := native.NewHomebrewAdapter(native.Options{}).Scan(ctx)
		if jsonOutput {
			return encodeJSON(out, report)
		}
		printHomebrewProposals(out, report, verbose)
		return nil

	case native.PipAdapterID:
		report := native.NewPipAdapter(native.PipOptions{}).Scan(ctx)
		if jsonOutput {
			return encodeJSON(out, report)
		}
		printPipProposals(out, report, verbose)
		return nil

	case native.ChromeAdapterID:
		report := native.NewChromeAdapter(native.ChromeOptions{}).Scan(ctx)
		if jsonOutput {
			return encodeJSON(out, report)
		}
		printChromeProposals(out, report, verbose)
		return nil

	case native.VSCodeAdapterID:
		report := native.NewVSCodeAdapter(native.VSCodeOptions{}).Scan(ctx)
		if jsonOutput {
			return encodeJSON(out, report)
		}
		printVSCodeProposals(out, report, verbose)
		return nil

	default:
		return fmt.Errorf("unsupported cleanup product %q: supported products are pip, chrome, vscode and homebrew", product)
	}
}

func encodeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printHomebrewProposals(out io.Writer, report native.Report, verbose bool) {
	fmt.Fprintln(out, "Native cleanup proposals (read-only; execution disabled)")
	fmt.Fprintf(out, "Product: homebrew (adapter %s v%s, state=%s)\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Native preview: %s (%s)\n", report.Preview.State, report.Preview.Reason)

	var allocations, reclaimMin, reclaimMax uint64
	var estimated int
	blocked := 0
	for _, proposal := range report.Proposals {
		allocations += proposal.ObservedAllocatedBytes
		if proposal.BlockedReason != "" {
			blocked++
		}
		if proposal.Reclaim.State == "estimated" && proposal.Reclaim.MinBytes != nil && proposal.Reclaim.MaxBytes != nil {
			estimated++
			reclaimMin += *proposal.Reclaim.MinBytes
			reclaimMax += *proposal.Reclaim.MaxBytes
		}
	}
	fmt.Fprintf(out, "Installations: %d; proposals: %d; blocked: %d; unknown: %d\n",
		len(report.Installations), len(report.Proposals), blocked, len(report.UnknownObjects))
	fmt.Fprintf(out, "Observed allocation: %d bytes; conditional reclaim: 0..%d bytes (%d estimated)\n", allocations, reclaimMax, estimated)

	if verbose {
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
		for _, proposal := range report.Proposals {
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
	} else {
		fmt.Fprintln(out, sampleNote(len(report.Proposals)))
		printSample(out, len(report.Proposals), func(index int) string {
			return proposalLine(report.Proposals[index])
		})
		fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
	}
	fmt.Fprintf(out, "Proposals: %d; executable: 0; deletion performed: false\n", len(report.Proposals))
}

func proposalLine(proposal native.CleanupProposal) string {
	line := fmt.Sprintf("  %s [%s/%s] %s allocated=%d",
		proposal.CandidateID, proposal.Risk, proposal.OperationType, proposal.Target.RelativePath, proposal.ObservedAllocatedBytes)
	if proposal.BlockedReason != "" {
		line += " blocked: " + proposal.BlockedReason
	}
	return line
}

func printPipProposals(out io.Writer, report native.PipReport, verbose bool) {
	fmt.Fprintln(out, "Pip wheel-cache proposals (read-only; execution requires clean --plan --product pip)")
	fmt.Fprintf(out, "Product: pip (adapter %s v%s, state=%s)\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "Interpreter state: %d interpreter(s)\n", len(report.Interpreters))
	fmt.Fprintf(out, "Cache root: %s\n", report.CacheCanonicalRoot)
	fmt.Fprintf(out, "Wheel cache: %s\n", report.WheelRoot)
	printPipSummary(out, report, verbose)

	if verbose {
		for _, interpreter := range report.Interpreters {
			fmt.Fprintf(out, "Interpreter: %s pip=%s python=%s state=%s\n",
				interpreter.Executable, interpreter.PipVersion, interpreter.PythonVersion, interpreter.State)
			fmt.Fprintf(out, "  prefix=%s cache=%s\n", interpreter.Prefix, interpreter.CacheRoot)
			for _, blocker := range interpreter.Blockers {
				fmt.Fprintln(out, "  blocker:", blocker)
			}
		}
		if report.HTTPCacheRoot != "" {
			fmt.Fprintln(out, "HTTP cache preserved (not inventoried):", report.HTTPCacheRoot)
		}
		if report.ActiveTransactions {
			fmt.Fprintln(out, "Active transactions: true")
		}
		targets := make([]string, 0, len(report.Targets))
		for _, target := range report.Targets {
			targets = append(targets, fmt.Sprintf("  remove %s allocated=%d", target.RelativePath, target.Allocated))
		}
		printAllLines(out, targets)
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
	}
	if report.State == native.StateDetected && len(report.Targets) == 0 {
		fmt.Fprintln(out, "Status: no_eligible_targets (verified wheel inventory is empty)")
	}
}

func printPipSummary(out io.Writer, report native.PipReport, verbose bool) {
	var planned uint64
	for _, target := range report.Targets {
		planned += target.Allocated
	}
	if report.HTTPCacheRoot != "" && !verbose {
		fmt.Fprintln(out, "HTTP cache preserved (not inventoried):", report.HTTPCacheRoot)
	}
	fmt.Fprintf(out, "Targets: %d; blocked: %d; unknown: %d; observed allocation: %d bytes; conditional reclaim: 0..%d bytes\n",
		len(report.Targets), len(report.Blocked), len(report.UnknownObjects), planned, planned)
	if !verbose {
		fmt.Fprintln(out, sampleNote(len(report.Targets)))
		printSample(out, len(report.Targets), func(index int) string {
			target := report.Targets[index]
			return fmt.Sprintf("  remove %s allocated=%d", target.RelativePath, target.Allocated)
		})
		if len(report.Targets) > 0 {
			fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
		}
	}
}

func printChromeProposals(out io.Writer, report native.ChromeReport, verbose bool) {
	fmt.Fprintln(out, "Chrome generated-cache proposals (read-only; execution requires clean --plan --product chrome)")
	fmt.Fprintf(out, "Product: chrome (adapter %s v%s, state=%s)\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "App bundle: %s installed=%t\n", report.AppPath, report.AppInstalled)
	fmt.Fprintf(out, "Cache root: %s\n", report.CanonicalRoot)
	fmt.Fprintf(out, "Profiles: %d; browser active: %t\n", len(report.Profiles), report.BrowserActive)

	var planned uint64
	for _, target := range report.Targets {
		planned += target.Allocated
	}
	fmt.Fprintf(out, "Targets: %d; blocked: %d; unknown: %d; observed allocation: %d bytes; conditional reclaim: 0..%d bytes\n",
		len(report.Targets), len(report.Blocked), len(report.UnknownObjects), planned, planned)
	if verbose {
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
		fmt.Fprintf(out, "Supported scope: %s\n", strings.Join(report.SupportedScope, "; "))
		fmt.Fprintf(out, "Preserved: %s\n", strings.Join(report.PreservedScope, "; "))
		for _, process := range report.ActiveProcesses {
			fmt.Fprintf(out, "  running pid=%d %s\n", process.PID, process.Command)
		}
		for _, target := range report.Targets {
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
	} else {
		fmt.Fprintln(out, sampleNote(len(report.Targets)))
		printSample(out, len(report.Targets), func(index int) string {
			target := report.Targets[index]
			return fmt.Sprintf("  remove %s allocated=%d", target.RelativePath, target.Allocated)
		})
		if len(report.Targets) > 0 {
			fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
		}
	}
	if report.BrowserActive {
		fmt.Fprintln(out, "Status: browser_active (quit Google Chrome before planning or applying)")
	} else if report.State == native.StateDetected && len(report.Targets) == 0 {
		fmt.Fprintln(out, "Status: no_eligible_targets (verified generated-cache inventory is empty)")
	}
}

func printVSCodeProposals(out io.Writer, report native.VSCodeReport, verbose bool) {
	fmt.Fprintln(out, "VS Code generated-cache proposals (read-only; execution requires clean --plan --product vscode)")
	fmt.Fprintf(out, "Product: vscode (adapter %s v%s, state=%s)\n", report.AdapterID, report.AdapterVersion, report.State)
	fmt.Fprintf(out, "App: %s installed=%t version=%s bundle=%s\n",
		report.AppPath, report.AppInstalled, report.AppVersion, report.AppBundleID)
	fmt.Fprintf(out, "User data: %s\n", report.CanonicalRoot)
	fmt.Fprintf(out, "Editor active: %t\n", report.AppActive)
	var planned uint64
	for _, target := range report.Targets {
		planned += target.Allocated
	}
	fmt.Fprintf(out, "Targets: %d; blocked: %d; unknown: %d; observed allocation: %d bytes; conditional reclaim: 0..%d bytes\n",
		len(report.Targets), len(report.Blocked), len(report.UnknownObjects), planned, planned)
	if verbose {
		for _, cache := range report.Caches {
			fmt.Fprintf(out, "Cache: %s state=%s path=%s targets=%d allocated=%d\n",
				cache.Name, cache.State, cache.Path, cache.Targets, cache.Allocated)
			if len(cache.Preserved) > 0 {
				fmt.Fprintln(out, "  preserved:", strings.Join(cache.Preserved, ", "))
			}
			for _, blocker := range cache.Blockers {
				fmt.Fprintln(out, "  blocker:", blocker)
			}
		}
		fmt.Fprintf(out, "Supported scope: %s\n", strings.Join(report.SupportedScope, "; "))
		fmt.Fprintf(out, "Preserved: %s\n", strings.Join(report.PreservedScope, "; "))
		for _, process := range report.ActiveProcesses {
			fmt.Fprintf(out, "  running pid=%d %s\n", process.PID, process.Command)
		}
		for _, target := range report.Targets {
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
	} else {
		fmt.Fprintln(out, sampleNote(len(report.Targets)))
		printSample(out, len(report.Targets), func(index int) string {
			target := report.Targets[index]
			return fmt.Sprintf("  remove %s allocated=%d", target.RelativePath, target.Allocated)
		})
		if len(report.Targets) > 0 {
			fmt.Fprintln(out, "Full detail: rerun with --verbose; JSON: --json")
		}
	}
	if report.AppActive {
		fmt.Fprintln(out, "Status: app_active (quit Visual Studio Code before planning or applying)")
	} else if report.State == native.StateDetected && len(report.Targets) == 0 {
		fmt.Fprintln(out, "Status: no_eligible_targets (verified generated-cache inventory is empty)")
	}
}

func printAllLines(out io.Writer, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(out, line)
	}
}
