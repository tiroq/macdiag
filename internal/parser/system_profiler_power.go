package parser

import (
	"encoding/json"
	"fmt"
)

// SystemProfilerPowerResult holds battery info from system_profiler SPPowerDataType -json.
type SystemProfilerPowerResult struct {
	CycleCount int
	Condition  string
}

// ParseSystemProfilerPower parses `system_profiler SPPowerDataType -json` output.
func ParseSystemProfilerPower(data []byte) (*SystemProfilerPowerResult, error) {
	result := &SystemProfilerPowerResult{}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("system_profiler_power: json unmarshal: %w", err)
	}
	powerRaw, ok := raw["SPPowerDataType"]
	if !ok {
		return result, nil
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(powerRaw, &entries); err != nil {
		return result, nil
	}
	for _, entry := range entries {
		itemsRaw, ok := entry["_items"]
		if !ok {
			continue
		}
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(itemsRaw, &items); err != nil {
			continue
		}
		for _, item := range items {
			if v, ok := item["sppower_battery_cycle_count"]; ok {
				var s string
				if json.Unmarshal(v, &s) == nil {
					var n int
					if _, err := fmt.Sscanf(s, "%d", &n); err == nil {
						result.CycleCount = n
					}
				}
			}
			if v, ok := item["sppower_battery_health"]; ok {
				var s string
				if json.Unmarshal(v, &s) == nil {
					result.Condition = s
				}
			}
		}
	}
	return result, nil
}
