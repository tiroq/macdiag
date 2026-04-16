package model

import "time"

type Sample struct {
	Timestamp  time.Time        `json:"timestamp"`
	Host       HostInfo         `json:"host"`
	CPU        CPUStats         `json:"cpu"`
	Memory     MemoryStats      `json:"memory"`
	Disk       DiskStats        `json:"disk"`
	Background BackgroundStats  `json:"background"`
	Power      PowerStats       `json:"power"`
	Thermal    ThermalStats     `json:"thermal"`
	Processes  []ProcessStat    `json:"processes,omitempty"`
	Errors     []CollectorError `json:"errors,omitempty"`
}

type HostInfo struct {
	Hostname  string `json:"hostname"`
	Model     string `json:"model"`
	OSVersion string `json:"os_version"`
	Arch      string `json:"arch"`
	TotalRAM  uint64 `json:"total_ram"`
}

type ProcessStat struct {
	PID        int     `json:"pid"`
	PPID       int     `json:"ppid"`
	User       string  `json:"user"`
	CPUPercent float64 `json:"cpu_percent"`
	MemPercent float64 `json:"mem_percent"`
	RSSBytes   uint64  `json:"rss_bytes,omitempty"`
	VSZBytes   uint64  `json:"vsz_bytes,omitempty"`
	State      string  `json:"state,omitempty"`
	Command    string  `json:"command"`
}

type CPUStats struct {
	Load1           float64       `json:"load1"`
	Load5           float64       `json:"load5"`
	Load15          float64       `json:"load15"`
	TopCPUProcesses []ProcessStat `json:"top_cpu_processes,omitempty"`
	KernelTaskCPU   float64       `json:"kernel_task_cpu,omitempty"`
}

type MemoryStats struct {
	TotalBytes      uint64 `json:"total_bytes"`
	FreeBytes       uint64 `json:"free_bytes"`
	UsedBytes       uint64 `json:"used_bytes"`
	CompressedBytes uint64 `json:"compressed_bytes,omitempty"`
	SwapUsedBytes   uint64 `json:"swap_used_bytes"`
	Pressure        string `json:"pressure"`
	PressureScore   int    `json:"pressure_score,omitempty"`
}

type DiskStats struct {
	RootFreeBytes    uint64  `json:"root_free_bytes"`
	RootTotalBytes   uint64  `json:"root_total_bytes,omitempty"`
	ReadBytesPerSec  float64 `json:"read_bytes_per_sec,omitempty"`
	WriteBytesPerSec float64 `json:"write_bytes_per_sec,omitempty"`
}

type BackgroundStats struct {
	SpotlightEnabled bool          `json:"spotlight_enabled"`
	SpotlightActive  bool          `json:"spotlight_active"`
	MDSCPUPercent    float64       `json:"mds_cpu_percent,omitempty"`
	MDWorkerCPU      float64       `json:"mdworker_cpu_percent,omitempty"`
	HeavyProcesses   []ProcessStat `json:"heavy_processes,omitempty"`
}

type PowerStats struct {
	OnAC       bool    `json:"on_ac"`
	BatteryPct float64 `json:"battery_pct,omitempty"`
	CycleCount int     `json:"cycle_count,omitempty"`
	Condition  string  `json:"condition,omitempty"`
}

type ThermalStats struct {
	VisibilityMode      string   `json:"visibility_mode"`
	CPUTempC            *float64 `json:"cpu_temp_c,omitempty"`
	FanRPM              *int     `json:"fan_rpm,omitempty"`
	ThermalPressureHint string   `json:"thermal_pressure_hint,omitempty"`
	ThrottlingSuspected bool     `json:"throttling_suspected"`
}

type CollectorError struct {
	Collector string `json:"collector"`
	Message   string `json:"message"`
}
