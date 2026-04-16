package analyzer

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
)

// RuleDiskIO fires when disk I/O throughput is unusually high.
type RuleDiskIO struct{}

func (r *RuleDiskIO) Evaluate(s *model.Sample) *model.Finding {
	disk := s.Disk
	totalMBs := (disk.ReadBytesPerSec + disk.WriteBytesPerSec) / (1024 * 1024)
	if totalMBs > 500 {
		return &model.Finding{
			RuleID:     "disk_io_high",
			Title:      "High Disk I/O Activity",
			Severity:   model.SeverityLow,
			Confidence: 0.7,
			Summary:    fmt.Sprintf("Disk I/O is %.1f MB/s which is elevated.", totalMBs),
			Evidence: map[string]any{
				"read_mb_s":  disk.ReadBytesPerSec / (1024 * 1024),
				"write_mb_s": disk.WriteBytesPerSec / (1024 * 1024),
			},
			Recommendation: []string{
				"Check for backup processes (Time Machine, etc.)",
				"Monitor with 'iostat -d 1'",
			},
		}
	}
	return nil
}
