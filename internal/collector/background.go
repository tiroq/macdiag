package collector

import (
	"context"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectBackground(ctx context.Context, r runner.Runner) (model.BackgroundStats, error) {
	var stats model.BackgroundStats

	if out, err := r.Run(ctx, "mdutil", "-s", "/"); err == nil {
		if res, err2 := parser.ParseMDUtil(out); err2 == nil {
			stats.SpotlightEnabled = res.Enabled
			stats.SpotlightActive = res.Indexing
		}
	}

	if out, err := r.Run(ctx, "ps", "aux"); err == nil {
		if res, err2 := parser.ParsePS(out); err2 == nil {
			for _, p := range res.Processes {
				cmd := strings.ToLower(p.Command)
				if strings.Contains(cmd, "mds_stores") || strings.Contains(cmd, "mdworker") {
					stats.HeavyProcesses = append(stats.HeavyProcesses, p)
					if strings.Contains(cmd, "mds_stores") {
						stats.MDSCPUPercent += p.CPUPercent
					} else {
						stats.MDWorkerCPU += p.CPUPercent
					}
				}
			}
		}
	}

	return stats, nil
}
