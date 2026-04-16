package export

import (
	"fmt"
	"io"
	"time"

	"github.com/tiroq/macdiag/internal/model"
)

// WriteMarkdown writes a human-readable Markdown report for the given session summary.
func WriteMarkdown(w io.Writer, summary model.SessionSummary) error {
	fmt.Fprintf(w, "# macdiag Report\n\n")
	fmt.Fprintf(w, "**Generated:** %s\n\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(w, "## Session Info\n\n")
	fmt.Fprintf(w, "| Field | Value |\n|-------|-------|\n")
	fmt.Fprintf(w, "| Host | %s |\n", summary.Meta.Host)
	fmt.Fprintf(w, "| Model | %s |\n", summary.Meta.Model)
	fmt.Fprintf(w, "| OS Version | %s |\n", summary.Meta.OSVersion)
	fmt.Fprintf(w, "| Start Time | %s |\n", summary.Meta.StartTime.Format(time.RFC3339))
	fmt.Fprintf(w, "| End Time | %s |\n", summary.Meta.EndTime.Format(time.RFC3339))
	fmt.Fprintf(w, "| Samples | %d |\n", summary.SampleCount)
	fmt.Fprintf(w, "\n## Summary\n\n")
	fmt.Fprintf(w, "- Peak Load (1m): %.2f\n", summary.PeakLoad1)
	fmt.Fprintf(w, "- Peak Swap Used: %.1f MB\n", float64(summary.PeakSwapBytes)/(1024*1024))
	fmt.Fprintf(w, "- Min Free Disk: %.1f%%\n", summary.MinFreeDiskPct)
	if summary.PeakCPUProc != "" {
		fmt.Fprintf(w, "- Peak CPU Process: %s\n", summary.PeakCPUProc)
	}
	fmt.Fprintf(w, "\n## Findings\n\n")
	if len(summary.Findings) == 0 {
		fmt.Fprintf(w, "_No issues detected._\n")
		return nil
	}
	for _, f := range summary.Findings {
		fmt.Fprintf(w, "### [%s] %s\n\n", f.Severity, f.Title)
		fmt.Fprintf(w, "**Rule:** `%s`  \n", f.RuleID)
		fmt.Fprintf(w, "**Confidence:** %.0f%%\n\n", f.Confidence*100)
		fmt.Fprintf(w, "%s\n\n", f.Summary)
		if len(f.Recommendation) > 0 {
			fmt.Fprintf(w, "**Recommendations:**\n")
			for _, rec := range f.Recommendation {
				fmt.Fprintf(w, "- %s\n", rec)
			}
			fmt.Fprintf(w, "\n")
		}
	}
	return nil
}
