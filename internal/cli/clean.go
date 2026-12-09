package cli

import (
	"context"
	"fmt"
	"os"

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
	Analyze    bool
	JSON       bool
	DryRun     bool
	Yes        bool
	NoColor    bool
}

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Clean caches or analyze disk usage",
	Long:  `Clean regenerable caches with safety levels, or run disk usage analysis without deleting files.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if cleanPlan {
			if cleanSafe || cleanDev || cleanAggressive || cleanAll || cleanDocker || cleanOllama || cleanChrome || cleanBrew || cleanXcode || cleanSystem || cleanAnalyze || cleanYes {
				return fmt.Errorf("--plan cannot be combined with legacy cleanup levels, components, --analyze or --yes")
			}
			return runStorageDiscovery(cmd, cleanJSON)
		}
		opts, err := resolveCleanOptions(cleanFlags{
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
			Analyze:    cleanAnalyze,
			JSON:       cleanJSON,
			DryRun:     cleanDryRun,
			Yes:        cleanYes,
			NoColor:    cleanNoColor,
		})
		if err != nil {
			return err
		}
		opts.Output = os.Stdout
		opts.Stderr = os.Stderr
		opts.Input = os.Stdin
		return cleanup.Run(context.Background(), opts)
	},
}

func resolveCleanOptions(f cleanFlags) (cleanup.Options, error) {
	levels := 0
	selectedLevel := ""
	if f.Safe {
		levels++
		selectedLevel = cleanup.LevelSafe
	}
	if f.Dev {
		levels++
		selectedLevel = cleanup.LevelDev
	}
	if f.Aggressive || f.All {
		levels++
		selectedLevel = cleanup.LevelAggressive
	}
	if levels > 1 {
		return cleanup.Options{}, fmt.Errorf("cannot specify multiple cleanup levels")
	}
	if selectedLevel == "" {
		selectedLevel = cleanup.LevelSafe
	}
	if f.JSON && !f.Analyze {
		return cleanup.Options{}, fmt.Errorf("--json requires --analyze")
	}

	hasLevel := f.Safe || f.Dev || f.Aggressive || f.All
	hasComponent := f.Docker || f.Ollama || f.Chrome || f.Brew || f.Xcode || f.System

	return cleanup.Options{
		Level:        selectedLevel,
		DryRun:       f.DryRun,
		SkipConfirm:  f.Yes,
		AnalyzeOnly:  f.Analyze,
		AnalyzeJSON:  f.JSON,
		NoColor:      f.NoColor,
		DoDocker:     f.Docker,
		DoOllama:     f.Ollama,
		DoChrome:     f.Chrome,
		DoHomebrew:   f.Brew,
		DoXcode:      f.Xcode,
		DoSystem:     f.System,
		DoDevCaches:  true,
		HasLevel:     hasLevel,
		HasComponent: hasComponent,
	}, nil
}

func init() {
	rootCmd.AddCommand(cleanCmd)

	cleanCmd.Flags().BoolVar(&cleanSafe, "safe", false, "Safe cleanup mode")
	cleanCmd.Flags().BoolVar(&cleanDev, "dev", false, "Safe + disposable development dependencies")
	cleanCmd.Flags().BoolVar(&cleanAggressive, "aggressive", false, "Destructive cleanup (prompts unless --yes)")
	cleanCmd.Flags().BoolVar(&cleanAll, "all", false, "Alias for --aggressive")

	cleanCmd.Flags().BoolVar(&cleanDocker, "docker", false, "Clean Docker only")
	cleanCmd.Flags().BoolVar(&cleanOllama, "ollama", false, "Clean Ollama only")
	cleanCmd.Flags().BoolVar(&cleanChrome, "chrome", false, "Clean Chrome only")
	cleanCmd.Flags().BoolVar(&cleanBrew, "brew", false, "Clean Homebrew only")
	cleanCmd.Flags().BoolVar(&cleanXcode, "xcode", false, "Clean Xcode only")
	cleanCmd.Flags().BoolVar(&cleanSystem, "system", false, "Clean macOS logs/trash only")

	cleanCmd.Flags().BoolVar(&cleanPlan, "plan", false, "Discover cleanup candidates without executing any action")
	cleanCmd.Flags().BoolVar(&cleanAnalyze, "analyze", false, "Analyze disk usage only (no deletion)")
	cleanCmd.Flags().BoolVar(&cleanJSON, "json", false, "Output JSON (requires --analyze or --plan)")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "Show what would be deleted")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "Skip aggressive confirmation")
	cleanCmd.Flags().BoolVar(&cleanNoColor, "no-color", false, "Disable colored output")
}
