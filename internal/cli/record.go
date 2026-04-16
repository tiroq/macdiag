package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/tiroq/macdiag/internal/app/record"
	exportpkg "github.com/tiroq/macdiag/internal/export"
)

var (
	recordDuration   time.Duration
	recordInterval   time.Duration
	recordSessionDir string
	recordExportPath string
)

var recordCmd = &cobra.Command{
	Use:   "record",
	Short: "Record diagnostics for a duration",
	Long:  `Record system diagnostics at a fixed interval for a given duration, then summarize.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		opts := record.Options{
			Duration:   recordDuration,
			Interval:   recordInterval,
			SessionDir: recordSessionDir,
		}
		summary, err := record.Run(context.Background(), opts)
		if err != nil {
			return err
		}
		if recordExportPath != "" {
			f, err := os.Create(recordExportPath)
			if err != nil {
				return fmt.Errorf("record: create export file: %w", err)
			}
			defer f.Close()
			return exportpkg.WriteMarkdown(f, *summary)
		}
		fmt.Printf("\nSession complete. %d samples collected.\n", summary.SampleCount)
		fmt.Printf("Findings: %d\n", len(summary.Findings))
		return nil
	},
}

func init() {
	recordCmd.Flags().DurationVarP(&recordDuration, "duration", "d", time.Minute, "Recording duration")
	recordCmd.Flags().DurationVarP(&recordInterval, "interval", "i", 5*time.Second, "Sample interval")
	recordCmd.Flags().StringVar(&recordSessionDir, "session-dir", "", "Session directory (default: ~/.macdiag/sessions)")
	recordCmd.Flags().StringVar(&recordExportPath, "export", "", "Export to markdown file after recording")
}
