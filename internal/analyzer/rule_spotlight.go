package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleSpotlight fires when Spotlight indexing is consuming significant CPU.
type RuleSpotlight struct{}

func (r *RuleSpotlight) Evaluate(s *model.Sample) *model.Finding {
	bg := s.Background
	totalMDCPU := bg.MDSCPUPercent + bg.MDWorkerCPU
	if bg.SpotlightActive && totalMDCPU > 50 {
		return &model.Finding{
			RuleID:     "spotlight_high_cpu",
			Title:      "Spotlight Indexing Using High CPU",
			Severity:   model.SeverityMedium,
			Confidence: 0.85,
			Summary:    fmt.Sprintf("Spotlight is actively indexing and using %.1f%% CPU.", totalMDCPU),
			Evidence: map[string]any{
				"mds_cpu":      bg.MDSCPUPercent,
				"mdworker_cpu": bg.MDWorkerCPU,
				"total_md_cpu": totalMDCPU,
			},
			Recommendation: []string{
				"This is usually temporary. Wait for indexing to complete.",
				"Check indexing progress in System Preferences > Spotlight",
			},
		}
	}
	return nil
}
