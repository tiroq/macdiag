package model

import "time"

type SessionMeta struct {
	SessionID   string    `json:"session_id"`
	Host        string    `json:"host"`
	Model       string    `json:"model"`
	OSVersion   string    `json:"os_version"`
	StartTime   time.Time `json:"start_time"`
	EndTime     time.Time `json:"end_time"`
	Interval    string    `json:"interval"`
	CommandMode string    `json:"command_mode"`
}

type SessionSummary struct {
	Meta           SessionMeta `json:"meta"`
	Findings       []Finding   `json:"findings"`
	SampleCount    int         `json:"sample_count"`
	PeakLoad1      float64     `json:"peak_load1"`
	PeakSwapBytes  uint64      `json:"peak_swap_bytes"`
	PeakCPUProc    string      `json:"peak_cpu_proc"`
	MinFreeDiskPct float64     `json:"min_free_disk_pct"`
}
