package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleDiskFree fires when root volume free space is low.
type RuleDiskFree struct{}

func (r *RuleDiskFree) Evaluate(s *model.Sample) *model.Finding {
	disk := s.Disk
	if disk.RootTotalBytes == 0 {
		return nil
	}
	freePct := float64(disk.RootFreeBytes) / float64(disk.RootTotalBytes) * 100
	freeGB := float64(disk.RootFreeBytes) / (1024 * 1024 * 1024)

	if freePct < 5 {
		return &model.Finding{
			RuleID:     "disk_free_critical",
			Title:      "Critically Low Disk Space",
			Severity:   model.SeverityHigh,
			Confidence: 0.99,
			Summary:    fmt.Sprintf("Root volume has only %.1f%% (%.1f GB) free.", freePct, freeGB),
			Evidence: map[string]any{
				"free_pct": freePct,
				"free_gb":  freeGB,
			},
			Recommendation: []string{
				"Run 'sudo du -sh /* | sort -rh | head' to find large directories",
				"Empty Trash",
				"Remove unused applications",
			},
		}
	} else if freePct < 15 {
		return &model.Finding{
			RuleID:     "disk_free_low",
			Title:      "Low Disk Space",
			Severity:   model.SeverityMedium,
			Confidence: 0.9,
			Summary:    fmt.Sprintf("Root volume has %.1f%% (%.1f GB) free.", freePct, freeGB),
			Evidence: map[string]any{
				"free_pct": freePct,
				"free_gb":  freeGB,
			},
			Recommendation: []string{
				"Consider cleaning up disk space",
				"Check ~/Library/Caches",
			},
		}
	}
	return nil
}
