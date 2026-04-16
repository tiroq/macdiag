package collector

import (
	"context"
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectMemory(ctx context.Context, r runner.Runner) (model.MemoryStats, error) {
	var stats model.MemoryStats
	var firstErr error

	if out, err := r.Run(ctx, "vm_stat"); err != nil {
		firstErr = fmt.Errorf("memory/vm_stat: %w", err)
	} else {
		if res, err2 := parser.ParseVMStat(out); err2 != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("memory/vmstat parse: %w", err2)
			}
		} else {
			stats.FreeBytes = res.FreeBytes
			stats.UsedBytes = res.UsedBytes
			stats.CompressedBytes = res.CompressedBytes
			stats.TotalBytes = res.TotalBytes
		}
	}

	if out, err := r.Run(ctx, "sysctl", "-n", "vm.swapusage"); err != nil {
		if firstErr == nil {
			firstErr = fmt.Errorf("memory/swapusage: %w", err)
		}
	} else {
		if res, err2 := parser.ParseSwapUsage(out); err2 == nil {
			stats.SwapUsedBytes = res.UsedBytes
		}
	}

	if out, err := r.Run(ctx, "memory_pressure"); err == nil {
		if res, err2 := parser.ParseMemoryPressure(out); err2 == nil {
			stats.Pressure = res.Level
			stats.PressureScore = res.Score
		}
	} else {
		stats.Pressure = "normal"
	}

	return stats, firstErr
}
