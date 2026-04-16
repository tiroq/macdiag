package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleThermal fires on thermal throttling or high CPU temperature.
type RuleThermal struct{}

func (r *RuleThermal) Evaluate(s *model.Sample) *model.Finding {
	th := s.Thermal
	if th.ThrottlingSuspected {
		return &model.Finding{
			RuleID:     "thermal_throttling",
			Title:      "CPU Thermal Throttling Detected",
			Severity:   model.SeverityHigh,
			Confidence: 0.8,
			Summary:    "CPU thermal throttling is active, reducing performance.",
			Evidence: map[string]any{
				"throttling":    true,
				"cpu_temp_c":    th.CPUTempC,
				"pressure_hint": th.ThermalPressureHint,
			},
			Recommendation: []string{
				"Ensure Mac is on a hard surface for proper ventilation",
				"Check for dust blocking vents",
				"Reduce CPU-intensive workloads",
			},
		}
	}
	if th.CPUTempC != nil && *th.CPUTempC > 90 {
		return &model.Finding{
			RuleID:     "thermal_high_temp",
			Title:      "High CPU Temperature",
			Severity:   model.SeverityMedium,
			Confidence: 0.85,
			Summary:    fmt.Sprintf("CPU temperature is %.1f°C which is elevated.", *th.CPUTempC),
			Evidence: map[string]any{
				"cpu_temp_c": *th.CPUTempC,
			},
			Recommendation: []string{
				"Ensure proper ventilation",
				"Close resource-intensive applications",
			},
		}
	}
	return nil
}
