package parser

import (
	"regexp"
	"strconv"
)

// PowerMetricsResult holds parsed powermetrics output.
type PowerMetricsResult struct {
	CPUTempC      *float64
	GPUTempC      *float64
	PackagePowerW float64
	CPUPowerW     float64
}

var pmCPUTempRe = regexp.MustCompile(`CPU die temperature:\s*([\d.]+)\s*C`)
var pmGPUTempRe = regexp.MustCompile(`GPU die temperature:\s*([\d.]+)\s*C`)
var pmPkgPowerRe = regexp.MustCompile(`Package power:\s*([\d.]+)\s*W`)
var pmCPUPowerRe = regexp.MustCompile(`CPU Power:\s*([\d.]+)\s*W`)

// ParsePowerMetrics parses powermetrics output for temperature and power data.
func ParsePowerMetrics(data []byte) (*PowerMetricsResult, error) {
	text := string(data)
	result := &PowerMetricsResult{}
	if m := pmCPUTempRe.FindStringSubmatch(text); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			result.CPUTempC = &v
		}
	}
	if m := pmGPUTempRe.FindStringSubmatch(text); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			result.GPUTempC = &v
		}
	}
	if m := pmPkgPowerRe.FindStringSubmatch(text); m != nil {
		result.PackagePowerW, _ = strconv.ParseFloat(m[1], 64)
	}
	if m := pmCPUPowerRe.FindStringSubmatch(text); m != nil {
		result.CPUPowerW, _ = strconv.ParseFloat(m[1], 64)
	}
	return result, nil
}
