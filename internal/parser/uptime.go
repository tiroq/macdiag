package parser

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// UptimeResult holds parsed load averages from the uptime command.
type UptimeResult struct {
	Load1     float64
	Load5     float64
	Load15    float64
	UptimeStr string
}

var uptimeLoadRe = regexp.MustCompile(`load averages?:\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)`)
var uptimeStrRe = regexp.MustCompile(`up\s+(.+?),\s+\d+ users?`)

// ParseUptime parses the output of the uptime command.
func ParseUptime(data []byte) (*UptimeResult, error) {
	line := strings.TrimSpace(string(data))
	m := uptimeLoadRe.FindStringSubmatch(line)
	if m == nil {
		return nil, fmt.Errorf("uptime: could not find load averages in: %q", line)
	}
	load1, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil, fmt.Errorf("uptime: parse load1: %w", err)
	}
	load5, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return nil, fmt.Errorf("uptime: parse load5: %w", err)
	}
	load15, err := strconv.ParseFloat(m[3], 64)
	if err != nil {
		return nil, fmt.Errorf("uptime: parse load15: %w", err)
	}
	uptimeStr := ""
	if um := uptimeStrRe.FindStringSubmatch(line); um != nil {
		uptimeStr = strings.TrimSpace(um[1])
	}
	return &UptimeResult{Load1: load1, Load5: load5, Load15: load15, UptimeStr: uptimeStr}, nil
}
