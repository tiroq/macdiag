package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleHeavyProcess fires when a single process is consuming excessive CPU.
type RuleHeavyProcess struct{}

func (r *RuleHeavyProcess) Evaluate(s *model.Sample) *model.Finding {
	var topProc model.ProcessStat
	for _, p := range s.CPU.TopCPUProcesses {
		if p.CPUPercent > topProc.CPUPercent {
			topProc = p
		}
	}
	if topProc.CPUPercent > 80 {
		return &model.Finding{
			RuleID:     "heavy_process",
			Title:      "High CPU Process Detected",
			Severity:   model.SeverityMedium,
			Confidence: 0.9,
			Summary:    fmt.Sprintf("Process '%s' (PID %d) is using %.1f%% CPU.", topProc.Command, topProc.PID, topProc.CPUPercent),
			Evidence: map[string]any{
				"pid":     topProc.PID,
				"command": topProc.Command,
				"cpu_pct": topProc.CPUPercent,
				"user":    topProc.User,
			},
			Recommendation: []string{
				fmt.Sprintf("Investigate process: ps aux | grep %d", topProc.PID),
				"Consider quitting the application if it's unresponsive",
			},
		}
	}
	return nil
}
