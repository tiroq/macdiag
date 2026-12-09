package cli

import (
	"context"
	"os"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/cleanup"
)

var (
	analyzeDeep    bool
	analyzeJSON    bool
	analyzeNoColor bool
)

var analyzeCmd = &cobra.Command{
	Use:   "analyze",
	Short: "Analyze disk usage without deleting files",
	Long:  `Alias for clean --analyze. Produces a disk usage report and does not delete files.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if analyzeDeep {
			return runStorageDiscovery(cmd, analyzeJSON)
		}
		return cleanup.Run(context.Background(), cleanup.Options{
			Level:       cleanup.LevelSafe,
			AnalyzeOnly: true,
			AnalyzeJSON: analyzeJSON,
			NoColor:     analyzeNoColor,
			Output:      os.Stdout,
			Stderr:      os.Stderr,
			Input:       os.Stdin,
			DoDevCaches: true,
		})
	},
}

func init() {
	rootCmd.AddCommand(analyzeCmd)
	analyzeCmd.Flags().BoolVar(&analyzeDeep, "deep", false, "Read-only APFS and cleanup rule discovery")
	analyzeCmd.Flags().BoolVar(&analyzeJSON, "json", false, "Output as JSON")
	analyzeCmd.Flags().BoolVar(&analyzeNoColor, "no-color", false, "Disable colored output")
}
