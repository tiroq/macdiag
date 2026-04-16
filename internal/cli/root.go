package cli

import (
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "macdiag",
	Short: "macOS diagnostic tool",
	Long: `macdiag is a production-quality CLI/TUI tool for diagnosing macOS performance issues.

It collects system metrics, analyzes them against diagnostic rules, and presents
findings in an actionable format.`,
}

// Execute runs the root command.
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	rootCmd.AddCommand(liveCmd)
	rootCmd.AddCommand(recordCmd)
	rootCmd.AddCommand(snapshotCmd)
	rootCmd.AddCommand(exportCmd)
}
