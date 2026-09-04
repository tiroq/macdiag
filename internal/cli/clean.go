package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup"
)

var (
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
	cleanDryRun     bool
	cleanYes        bool
	cleanNoColor    bool
)

var cleanCmd = &cobra.Command{
	Use:   "clean",
	Short: "Clean caches or analyze disk usage",
	Long:  `Clean regenerable caches with safety levels, or run disk usage analysis without deleting files.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		levels := 0
		selectedLevel := ""
		if cleanSafe {
			levels++
			selectedLevel = cleanup.LevelSafe
		}
		if cleanDev {
			levels++
			selectedLevel = cleanup.LevelDev
		}
		if cleanAggressive || cleanAll {
			levels++
			selectedLevel = cleanup.LevelAggressive
		}
		if levels > 1 {
			return fmt.Errorf("cannot specify multiple cleanup levels")
		}
		if selectedLevel == "" {
			selectedLevel = cleanup.LevelSafe
		}

		hasLevel := cleanSafe || cleanDev || cleanAggressive || cleanAll
		hasComponent := cleanDocker || cleanOllama || cleanChrome || cleanBrew || cleanXcode || cleanSystem

		opts := cleanup.Options{
			Level:        selectedLevel,
			DryRun:       cleanDryRun,
			SkipConfirm:  cleanYes,
			AnalyzeOnly:  cleanAnalyze,
			NoColor:      cleanNoColor,
			Output:       os.Stdout,
			Stderr:       os.Stderr,
			Input:        os.Stdin,
			DoDocker:     cleanDocker,
			DoOllama:     cleanOllama,
			DoChrome:     cleanChrome,
			DoHomebrew:   cleanBrew,
			DoXcode:      cleanXcode,
			DoSystem:     cleanSystem,
			DoDevCaches:  true,
			HasLevel:     hasLevel,
			HasComponent: hasComponent,
		}
		return cleanup.Run(context.Background(), opts)
	},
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

	cleanCmd.Flags().BoolVar(&cleanAnalyze, "analyze", false, "Analyze disk usage only (no deletion)")
	cleanCmd.Flags().BoolVar(&cleanDryRun, "dry-run", false, "Show what would be deleted")
	cleanCmd.Flags().BoolVar(&cleanYes, "yes", false, "Skip aggressive confirmation")
	cleanCmd.Flags().BoolVar(&cleanNoColor, "no-color", false, "Disable colored output")
}
