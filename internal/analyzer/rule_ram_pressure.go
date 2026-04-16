package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleRAMPressure fires on elevated or critical memory pressure.
type RuleRAMPressure struct{}

func (r *RuleRAMPressure) Evaluate(s *model.Sample) *model.Finding {
	mem := s.Memory
	switch mem.Pressure {
	case "critical":
		return &model.Finding{
			RuleID:     "ram_pressure_critical",
			Title:      "Critical Memory Pressure",
			Severity:   model.SeverityHigh,
			Confidence: 0.95,
			Summary:    fmt.Sprintf("Memory pressure is critical (score: %d). System may be severely swapping.", mem.PressureScore),
			Evidence: map[string]any{
				"pressure":       mem.Pressure,
				"pressure_score": mem.PressureScore,
				"swap_used_gb":   float64(mem.SwapUsedBytes) / (1024 * 1024 * 1024),
			},
			Recommendation: []string{
				"Close unused applications",
				"Consider adding more RAM",
				"Check for memory leaks with 'leaks <pid>'",
			},
		}
	case "warn":
		return &model.Finding{
			RuleID:     "ram_pressure_warn",
			Title:      "Elevated Memory Pressure",
			Severity:   model.SeverityMedium,
			Confidence: 0.8,
			Summary:    fmt.Sprintf("Memory pressure is elevated (score: %d).", mem.PressureScore),
			Evidence: map[string]any{
				"pressure":       mem.Pressure,
				"pressure_score": mem.PressureScore,
			},
			Recommendation: []string{
				"Close unused applications",
				"Monitor swap usage",
			},
		}
	}
	return nil
}
