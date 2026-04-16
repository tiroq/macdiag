package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RulePower fires on low battery or worn battery.
type RulePower struct{}

func (r *RulePower) Evaluate(s *model.Sample) *model.Finding {
	pwr := s.Power
	if !pwr.OnAC && pwr.BatteryPct < 20 && pwr.BatteryPct > 0 {
		return &model.Finding{
			RuleID:     "battery_low",
			Title:      "Low Battery",
			Severity:   model.SeverityMedium,
			Confidence: 0.99,
			Summary:    fmt.Sprintf("Battery is at %.0f%% and not charging.", pwr.BatteryPct),
			Evidence: map[string]any{
				"battery_pct": pwr.BatteryPct,
				"on_ac":       pwr.OnAC,
			},
			Recommendation: []string{
				"Connect to power source",
			},
		}
	}
	if pwr.CycleCount > 1000 {
		return &model.Finding{
			RuleID:     "battery_worn",
			Title:      "Battery Wear Detected",
			Severity:   model.SeverityLow,
			Confidence: 0.9,
			Summary:    fmt.Sprintf("Battery has %d charge cycles (high).", pwr.CycleCount),
			Evidence: map[string]any{
				"cycle_count": pwr.CycleCount,
				"condition":   pwr.Condition,
			},
			Recommendation: []string{
				"Consider battery replacement",
				"Check Battery Health in System Information",
			},
		}
	}
	return nil
}
