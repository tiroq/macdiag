package collector

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectDisk(ctx context.Context, r runner.Runner) (model.DiskStats, error) {
	var stats model.DiskStats
	var firstErr error

	if out, err := r.Run(ctx, "df", "-k", "/"); err != nil {
		firstErr = fmt.Errorf("disk/df: %w", err)
	} else {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) >= 2 {
			fields := strings.Fields(lines[1])
			if len(fields) >= 4 {
				totalKB, _ := strconv.ParseUint(fields[1], 10, 64)
				freeKB, _ := strconv.ParseUint(fields[3], 10, 64)
				stats.RootTotalBytes = totalKB * 1024
				stats.RootFreeBytes = freeKB * 1024
			}
		}
	}

	if out, err := r.Run(ctx, "iostat", "-d", "-c", "2"); err == nil {
		if res, err2 := parser.ParseIOStat(out); err2 == nil {
			// iostat -d provides total throughput only; stored in ReadBytesPerSec
			// as the combined I/O metric. WriteBytesPerSec is not available from
			// this source.
			stats.ReadBytesPerSec = res.TotalMBPerSec * 1024 * 1024
		}
	}

	return stats, firstErr
}
