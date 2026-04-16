package parser

import (
	"regexp"
	"strconv"
	"strings"
)

// PMSetResult holds parsed pmset output.
type PMSetResult struct {
	OnAC          bool
	BatteryPct    float64
	CycleCount    int
	Condition     string
	TimeRemaining string
}

var pmsetBattPctRe = regexp.MustCompile(`(\d+)%;`)
var pmsetCycleRe = regexp.MustCompile(`(?i)cycle count\s*=\s*(\d+)`)
var pmsetConditionRe = regexp.MustCompile(`(?i)condition\s*=\s*(\w[\w ]+)`)

// ParsePMSet parses `pmset -g batt` output.
func ParsePMSet(data []byte) (*PMSetResult, error) {
	text := string(data)
	result := &PMSetResult{}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "ac power") {
		result.OnAC = true
	}
	if m := pmsetBattPctRe.FindStringSubmatch(text); m != nil {
		pct, _ := strconv.ParseFloat(m[1], 64)
		result.BatteryPct = pct
	}
	if m := pmsetCycleRe.FindStringSubmatch(text); m != nil {
		result.CycleCount, _ = strconv.Atoi(m[1])
	}
	if m := pmsetConditionRe.FindStringSubmatch(text); m != nil {
		cond := strings.TrimSpace(m[1])
		if len(cond) > 0 {
			result.Condition = strings.ToUpper(cond[:1]) + cond[1:]
		}
	}
	return result, nil
}
