package cli

import (
	"github.com/spf13/cobra"
	appexport "github.com/tiroq/macdiag/internal/app/export"
)

var (
	exportSessionID  string
	exportFormat     string
	exportOutput     string
	exportSessionDir string
)

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export a recorded session to markdown or JSON",
	Long:  `Export a previously recorded session. Defaults to the most recent session.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return appexport.Run(appexport.Options{
			SessionID:  exportSessionID,
			Format:     exportFormat,
			OutputPath: exportOutput,
			SessionDir: exportSessionDir,
		})
	},
}

func init() {
	exportCmd.Flags().StringVar(&exportSessionID, "session", "", "Session ID (default: latest)")
	exportCmd.Flags().StringVarP(&exportFormat, "format", "f", "markdown", "Output format: markdown or json")
	exportCmd.Flags().StringVarP(&exportOutput, "output", "o", "", "Output file path")
	exportCmd.Flags().StringVar(&exportSessionDir, "session-dir", "", "Session directory (default: ~/.macdiag/sessions)")
}
