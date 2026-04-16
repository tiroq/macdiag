package cli

import (
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/live"
)

var liveInterval time.Duration

var liveCmd = &cobra.Command{
	Use:   "live",
	Short: "Start live TUI monitor",
	Long:  `Start a live terminal UI that monitors system performance in real time.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return live.Run(liveInterval)
	},
}

func init() {
	liveCmd.Flags().DurationVarP(&liveInterval, "interval", "i", 2*time.Second, "Refresh interval")
}
