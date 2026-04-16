package collector

import (
	"context"
	"fmt"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectHost(ctx context.Context, r runner.Runner) (model.HostInfo, []model.CollectorError) {
	var info model.HostInfo
	var errs []model.CollectorError

	if out, err := r.Run(ctx, "hostname"); err == nil {
		info.Hostname = strings.TrimSpace(string(out))
	} else {
		errs = append(errs, model.CollectorError{Collector: "host/hostname", Message: err.Error()})
	}

	if out, err := r.Run(ctx, "uname", "-m"); err == nil {
		info.Arch = strings.TrimSpace(string(out))
	} else {
		errs = append(errs, model.CollectorError{Collector: "host/arch", Message: err.Error()})
	}

	if out, err := r.Run(ctx, "sw_vers", "-productVersion"); err == nil {
		info.OSVersion = strings.TrimSpace(string(out))
	} else {
		errs = append(errs, model.CollectorError{Collector: "host/osversion", Message: err.Error()})
	}

	if out, err := r.Run(ctx, "sysctl", "-n", "hw.model"); err == nil {
		info.Model = strings.TrimSpace(string(out))
	} else {
		errs = append(errs, model.CollectorError{Collector: "host/model", Message: err.Error()})
	}

	if out, err := r.Run(ctx, "sysctl", "-n", "hw.memsize"); err == nil {
		var n uint64
		if _, err2 := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &n); err2 == nil {
			info.TotalRAM = n
		}
	} else {
		errs = append(errs, model.CollectorError{Collector: "host/memsize", Message: err.Error()})
	}

	return info, errs
}
