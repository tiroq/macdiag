package collector

import (
	"context"
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectCPU(ctx context.Context, r runner.Runner) (model.CPUStats, error) {
	var stats model.CPUStats
	var firstErr error

	out, err := r.Run(ctx, "uptime")
	if err != nil {
		firstErr = fmt.Errorf("cpu/uptime: %w", err)
	} else {
		res, err2 := parser.ParseUptime(out)
		if err2 != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("cpu/uptime parse: %w", err2)
			}
		} else {
			stats.Load1 = res.Load1
			stats.Load5 = res.Load5
			stats.Load15 = res.Load15
		}
	}

	topOut, err := r.Run(ctx, "top", "-l", "1", "-n", "20", "-stats", "pid,command,cpu,mem,state,ppid,user")
	if err == nil {
		if topRes, err2 := parser.ParseTop(topOut); err2 == nil {
			stats.TopCPUProcesses = topRes.Processes
			for _, p := range topRes.Processes {
				if p.Command == "kernel_task" {
					stats.KernelTaskCPU = p.CPUPercent
					break
				}
			}
		}
	}

	return stats, firstErr
}
