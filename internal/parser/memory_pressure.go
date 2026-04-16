package parser

import (
	"regexp"
	"strconv"
	"strings"
)

// MemoryPressureResult holds the parsed memory_pressure output.
type MemoryPressureResult struct {
	Level string
	Score int
}

var memPressureScoreRe = regexp.MustCompile(`System-wide memory pressure:\s*(\d+)%`)
var memPressureLevelRe = regexp.MustCompile(`(?i)memory pressure is at (\w+) level`)

// ParseMemoryPressure parses output of the macOS memory_pressure command.
func ParseMemoryPressure(data []byte) (*MemoryPressureResult, error) {
	text := string(data)
	result := &MemoryPressureResult{Level: "normal"}
	if m := memPressureScoreRe.FindStringSubmatch(text); m != nil {
		score, _ := strconv.Atoi(m[1])
		result.Score = score
	}
	if m := memPressureLevelRe.FindStringSubmatch(text); m != nil {
		switch strings.ToUpper(m[1]) {
		case "WARNING":
			result.Level = "warn"
		case "CRITICAL":
			result.Level = "critical"
		default:
			result.Level = "normal"
		}
	} else {
		upper := strings.ToUpper(text)
		if strings.Contains(upper, "CRITICAL") {
			result.Level = "critical"
		} else if strings.Contains(upper, "WARNING") || strings.Contains(upper, "WARN") {
			result.Level = "warn"
		}
	}
	return result, nil
}
