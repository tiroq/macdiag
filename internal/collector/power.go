package collector

import (
	"context"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectPower(ctx context.Context, r runner.Runner) (model.PowerStats, error) {
	var stats model.PowerStats

	if out, err := r.Run(ctx, "pmset", "-g", "batt"); err == nil {
		if res, err2 := parser.ParsePMSet(out); err2 == nil {
			stats.OnAC = res.OnAC
			stats.BatteryPct = res.BatteryPct
		}
	}

	if out, err := r.Run(ctx, "system_profiler", "SPPowerDataType", "-json"); err == nil {
		if res, err2 := parser.ParseSystemProfilerPower(out); err2 == nil {
			stats.CycleCount = res.CycleCount
			stats.Condition = res.Condition
		}
	}

	return stats, nil
}
