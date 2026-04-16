package analyzer

import (
	"github.com/tiroq/macdiag/internal/model"
)

// Rollup computes a SessionSummary from multiple samples and their deduplicated findings.
func Rollup(meta model.SessionMeta, samples []*model.Sample, findings []model.Finding) model.SessionSummary {
	summary := model.SessionSummary{
		Meta:        meta,
		Findings:    findings,
		SampleCount: len(samples),
	}

	var peakCPUPct float64
	for _, s := range samples {
		if s.CPU.Load1 > summary.PeakLoad1 {
			summary.PeakLoad1 = s.CPU.Load1
		}
		if s.Memory.SwapUsedBytes > summary.PeakSwapBytes {
			summary.PeakSwapBytes = s.Memory.SwapUsedBytes
		}
		if s.Disk.RootTotalBytes > 0 {
			freePct := float64(s.Disk.RootFreeBytes) / float64(s.Disk.RootTotalBytes) * 100
			if summary.MinFreeDiskPct == 0 || freePct < summary.MinFreeDiskPct {
				summary.MinFreeDiskPct = freePct
			}
		}
		for _, p := range s.CPU.TopCPUProcesses {
			if p.CPUPercent > peakCPUPct {
				peakCPUPct = p.CPUPercent
				summary.PeakCPUProc = p.Command
			}
		}
	}

	return summary
}

// DedupeFindings returns findings with duplicate RuleIDs removed, keeping the
// first occurrence of each rule.
func DedupeFindings(findings []model.Finding) []model.Finding {
	seen := make(map[string]bool)
	var out []model.Finding
	for _, f := range findings {
		if !seen[f.RuleID] {
			seen[f.RuleID] = true
			out = append(out, f)
		}
	}
	return out
}
