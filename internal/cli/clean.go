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
}

// Seams keep the CLI safety matrix testable without touching the real filesystem.
var (
	cleanDiscoveryRunner = runStorageDiscovery
	cleanAnalysisRunner  = runCleanAnalysis
	cleanProposalsRunner = runNativeProposals
)

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Inspect disk usage without deleting files",
	Long: `Inspect storage without deleting anything. Legacy cleanup mutation is disabled
until a reviewed execution policy exists. Levels, component selectors, --yes and
--dry-run return an explicit error instead of deleting or silently ignoring flags.`,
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
		}
		if err := validateCleanFlags(f); err != nil {
			return err
		}
		if f.Analyze {
			return cleanAnalysisRunner(cmd, f)
		}
		if f.Proposals {
			return cleanProposalsRunner(cmd, f.JSON)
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
		return fmt.Errorf("%w: --yes cannot bypass the safety gate", cleanup.ErrLegacyMutationDisabled)
	}
	if f.DryRun {
		return fmt.Errorf("%w: --dry-run is only meaningful for legacy mutation", cleanup.ErrLegacyMutationDisabled)
	}
	modes := 0
	for _, selected := range []bool{f.Plan, f.Analyze, f.Proposals} {
		if selected {
			modes++
		}
	}
	if modes > 1 {
		return fmt.Errorf("--plan, --analyze and --proposals are mutually exclusive")
	}
	if f.JSON && modes == 0 {
		return fmt.Errorf("--json requires --analyze, --plan or --proposals")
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

	cleanCmd.Flags().BoolVar(&cleanPlan, "plan", false, "Read-only storage discovery (default)")
	cleanCmd.Flags().BoolVar(&cleanAnalyze, "analyze", false, "Read-only disk usage analysis")
	cleanCmd.Flags().BoolVar(&cleanProposals, "proposals", false, "Read-only native cleanup proposals")
	cleanCmd.Flags().BoolVar(&cleanJSON, "json", false, "Output JSON (requires --analyze, --plan or --proposals)")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "Rejected: legacy cleanup is disabled")
	cleanCmd.Flags().BoolVar(&cleanNoColor, "no-color", false, "Disable colored output")
}
