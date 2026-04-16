package collector

import (
	"context"
	"fmt"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectThermal(ctx context.Context, r runner.Runner) (model.ThermalStats, error) {
	var stats model.ThermalStats
	stats.VisibilityMode = "unknown"

	if out, err := r.Run(ctx, "powermetrics", "--samplers", "cpu_power,thermal", "-n", "1", "-i", "1000"); err == nil {
		if res, err2 := parser.ParsePowerMetrics(out); err2 == nil {
			stats.CPUTempC = res.CPUTempC
		}
	}

	if out, err := r.Run(ctx, "sysctl", "-n", "machdep.xcpm.cpu_thermal_level"); err == nil {
		var level int
		if _, err2 := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &level); err2 == nil && level > 0 {
			stats.ThrottlingSuspected = true
		}
	}

	return stats, nil
}
