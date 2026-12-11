package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup"
)

var (
	cleanPlan       bool
	cleanSafe       bool
	cleanDev        bool
	cleanAggressive bool
	cleanAll        bool
	cleanDocker     bool
	cleanOllama     bool
	cleanChrome     bool
	cleanBrew       bool
	cleanXcode      bool
	cleanSystem     bool
	cleanAnalyze    bool
	cleanProposals  bool
	cleanJSON       bool
	cleanDryRun     bool
	cleanYes        bool
	cleanNoColor    bool
	cleanVerbose    bool
	cleanProduct    string
	cleanApply      string
	cleanConfirm    string
)

type cleanFlags struct {
	Safe       bool
	Dev        bool
	Aggressive bool
	All        bool
	Docker     bool
	Ollama     bool
	Chrome     bool
	Brew       bool
	Xcode      bool
	System     bool
	Plan       bool
	Analyze    bool
	Proposals  bool
	JSON       bool
	DryRun     bool
	Yes        bool
	NoColor    bool
	Verbose    bool
	Product    string
	Apply      string
	Confirm    string
}

// Seams keep the CLI safety matrix testable without touching the real filesystem.
var (
	cleanDiscoveryRunner = runStorageDiscovery
	cleanAnalysisRunner  = runCleanAnalysis
	cleanProposalsRunner = runNativeProposals
	cleanPlanRunner      = runCleanupPlan
	cleanApplyRunner     = runCleanupApply
)

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Inspect storage and apply reviewed cache cleanup plans",
	Long: `Inspect storage without deleting anything, or generate and apply a bounded,
explicitly confirmed pip wheel-cache or Chrome generated-cache cleanup plan.
Legacy cleanup mutation stays disabled. Levels, component selectors, --yes and --dry-run return an explicit
error instead of deleting or silently ignoring flags.`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		f := cleanFlags{
			Safe:       cleanSafe,
			Dev:        cleanDev,
			Aggressive: cleanAggressive,
			All:        cleanAll,
			Docker:     cleanDocker,
			Ollama:     cleanOllama,
			Chrome:     cleanChrome,
			Brew:       cleanBrew,
			Xcode:      cleanXcode,
			System:     cleanSystem,
			Plan:       cleanPlan,
			Analyze:    cleanAnalyze,
			Proposals:  cleanProposals,
			JSON:       cleanJSON,
			DryRun:     cleanDryRun,
			Yes:        cleanYes,
			NoColor:    cleanNoColor,
			Verbose:    cleanVerbose,
			Product:    strings.ToLower(strings.TrimSpace(cleanProduct)),
			Apply:      strings.TrimSpace(cleanApply),
			Confirm:    strings.TrimSpace(cleanConfirm),
		}
		if err := validateCleanFlags(f); err != nil {
			return err
		}
		if f.Analyze {
			return cleanAnalysisRunner(cmd, f)
		}
		if f.Apply != "" {
			return cleanApplyRunner(cmd, f)
		}
		if f.Proposals {
			return cleanProposalsRunner(cmd, f.Product, f.JSON, f.Verbose)
		}
		if f.Plan && f.Product != "" {
			return cleanPlanRunner(cmd, f)
		}
		return cleanDiscoveryRunner(cmd, f.JSON)
	},
}

func validateCleanFlags(f cleanFlags) error {
	var selectors []string
	add := func(selected bool, name string) {
		if selected {
			selectors = append(selectors, name)
		}
	}
	add(f.Safe, "--safe")
	add(f.Dev, "--dev")
	add(f.Aggressive, "--aggressive")
	add(f.All, "--all")
	add(f.Docker, "--docker")
	add(f.Ollama, "--ollama")
	add(f.Chrome, "--chrome")
	add(f.Brew, "--brew")
	add(f.Xcode, "--xcode")
	add(f.System, "--system")
	if len(selectors) > 0 {
		return fmt.Errorf("%w: %s; use 'macdiag clean --plan' to inspect storage", cleanup.ErrLegacyMutationDisabled, strings.Join(selectors, ", "))
	}
	if f.Yes {
		return fmt.Errorf("%w: --yes cannot bypass the safety gate; use --apply <plan-id> --confirm <plan-id>", cleanup.ErrLegacyMutationDisabled)
	}
	if f.DryRun {
		return fmt.Errorf("%w: --dry-run is only meaningful for legacy mutation", cleanup.ErrLegacyMutationDisabled)
	}

	switch f.Product {
	case "", "pip", "chrome", "vscode", "homebrew":
	default:
		return fmt.Errorf("unsupported cleanup product %q: supported products are pip, chrome, vscode and homebrew", f.Product)
	}
	if f.Apply != "" && f.Product != "" {
		return fmt.Errorf("--product cannot override --apply; the plan carries its product")
	}
	if f.Product != "" && !f.Proposals && !f.Plan {
		return fmt.Errorf("--product requires --proposals or --plan")
	}
	if f.Confirm != "" && f.Apply == "" {
		return fmt.Errorf("--confirm requires --apply <plan-id>")
	}

	modes := 0
	if f.Plan {
		modes++
	}
	if f.Analyze {
		modes++
	}
	if f.Proposals {
		modes++
	}
	if f.Apply != "" {
		modes++
	}
	if modes > 1 {
		return fmt.Errorf("--plan, --analyze, --proposals and --apply are mutually exclusive")
	}
	if f.JSON && modes == 0 {
		return fmt.Errorf("--json requires --analyze, --plan, --proposals or --apply")
	}
	return nil
}

func runCleanAnalysis(cmd *cobra.Command, f cleanFlags) error {
	return cleanup.Run(cmd.Context(), cleanup.Options{
		Level:       cleanup.LevelSafe,
		AnalyzeOnly: true,
		AnalyzeJSON: f.JSON,
		NoColor:     f.NoColor,
		Output:      cmd.OutOrStdout(),
		Stderr:      cmd.ErrOrStderr(),
		Input:       cmd.InOrStdin(),
	})
}

func init() {
	rootCmd.AddCommand(cleanCmd)

	cleanCmd.Flags().BoolVar(&cleanSafe, "safe", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanDev, "dev", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanAggressive, "aggressive", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanAll, "all", false, "Rejected: legacy cleanup is disabled")

	cleanCmd.Flags().BoolVar(&cleanDocker, "docker", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanOllama, "ollama", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanChrome, "chrome", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanBrew, "brew", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanXcode, "xcode", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanSystem, "system", false, "Rejected: legacy cleanup is disabled")

	cleanCmd.Flags().BoolVar(&cleanPlan, "plan", false, "Plan cleanup (requires --product) or read-only storage discovery")
	cleanCmd.Flags().BoolVar(&cleanAnalyze, "analyze", false, "Read-only disk usage analysis")
	cleanCmd.Flags().BoolVar(&cleanProposals, "proposals", false, "Read-only native cleanup proposals")
	cleanCmd.Flags().BoolVar(&cleanJSON, "json", false, "Output JSON (requires --analyze, --plan, --proposals or --apply)")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "Rejected: use --apply and --confirm")
	cleanCmd.Flags().BoolVar(&cleanNoColor, "no-color", false, "Disable colored output")
	cleanCmd.Flags().BoolVar(&cleanVerbose, "verbose", false, "Print every path instead of a bounded sample")
	cleanCmd.Flags().StringVar(&cleanProduct, "product", "", "Cleanup product: pip, chrome, vscode or homebrew (proposals/plan)")
	cleanCmd.Flags().StringVar(&cleanApply, "apply", "", "Apply a saved plan by exact plan ID")
	cleanCmd.Flags().StringVar(&cleanConfirm, "confirm", "", "Exact plan ID confirmation for non-interactive --apply")
}
