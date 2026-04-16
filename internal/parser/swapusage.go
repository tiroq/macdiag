package parser

import (
	"fmt"
	"regexp"
	"strconv"
)

// SwapUsageResult holds parsed swap usage.
type SwapUsageResult struct {
	TotalBytes uint64
	UsedBytes  uint64
	FreeBytes  uint64
}

var swapRe = regexp.MustCompile(`total\s*=\s*([\d.]+)(\w+)\s+used\s*=\s*([\d.]+)(\w+)\s+free\s*=\s*([\d.]+)(\w+)`)

// ParseSwapUsage parses the output of `sysctl -n vm.swapusage`.
func ParseSwapUsage(data []byte) (*SwapUsageResult, error) {
	m := swapRe.FindStringSubmatch(string(data))
	if m == nil {
		return nil, fmt.Errorf("swapusage: no match in: %q", string(data))
	}
	total, err := parseSwapVal(m[1], m[2])
	if err != nil {
		return nil, err
	}
	used, err := parseSwapVal(m[3], m[4])
	if err != nil {
		return nil, err
	}
	free, err := parseSwapVal(m[5], m[6])
	if err != nil {
		return nil, err
	}
	return &SwapUsageResult{TotalBytes: total, UsedBytes: used, FreeBytes: free}, nil
}

func parseSwapVal(numStr, unit string) (uint64, error) {
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, fmt.Errorf("swapusage: parse %q: %w", numStr, err)
	}
	switch unit {
	case "K":
		v *= 1024
	case "M":
		v *= 1024 * 1024
	case "G":
		v *= 1024 * 1024 * 1024
	}
	return uint64(v), nil
}
