package cli

import (
	"context"
	"os"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/snapshot"
)

var snapshotJSON bool

var snapshotCmd = &cobra.Command{
	Use:   "snapshot",
	Short: "Take a single diagnostic snapshot",
	Long:  `Collect one sample and print a summary (or JSON with --json).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return snapshot.Run(context.Background(), snapshot.Options{
			JSONOut: snapshotJSON,
			Output:  os.Stdout,
		})
	},
}

func init() {
	snapshotCmd.Flags().BoolVar(&snapshotJSON, "json", false, "Output as JSON")
}
