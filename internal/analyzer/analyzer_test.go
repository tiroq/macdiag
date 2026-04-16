package analyzer_test

import (
	"testing"

	"github.com/tiroq/macdiag/internal/analyzer"
	"github.com/tiroq/macdiag/internal/model"
)

func makeSample() *model.Sample {
	return &model.Sample{}
}

func TestAnalyzerNoFindings(t *testing.T) {
	a := analyzer.New()
	s := makeSample()
	s.Memory.Pressure = "normal"
	s.Disk.RootTotalBytes = 100 * 1024 * 1024 * 1024 // 100 GB
	s.Disk.RootFreeBytes = 50 * 1024 * 1024 * 1024   // 50 GB (50%)
	findings := a.Analyze(s)
	if len(findings) != 0 {
		t.Errorf("expected 0 findings, got %d: %+v", len(findings), findings)
	}
}

func TestRuleRAMPressureCritical(t *testing.T) {
	r := &analyzer.RuleRAMPressure{}
	s := makeSample()
	s.Memory.Pressure = "critical"
	s.Memory.PressureScore = 95
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.Severity != model.SeverityHigh {
		t.Errorf("Severity: got %q, want %q", f.Severity, model.SeverityHigh)
	}
	if f.RuleID != "ram_pressure_critical" {
		t.Errorf("RuleID: got %q", f.RuleID)
	}
}

func TestRuleRAMPressureWarn(t *testing.T) {
	r := &analyzer.RuleRAMPressure{}
	s := makeSample()
	s.Memory.Pressure = "warn"
	s.Memory.PressureScore = 55
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.Severity != model.SeverityMedium {
		t.Errorf("Severity: got %q, want %q", f.Severity, model.SeverityMedium)
	}
}

func TestRuleRAMPressureNormal(t *testing.T) {
	r := &analyzer.RuleRAMPressure{}
	s := makeSample()
	s.Memory.Pressure = "normal"
	if f := r.Evaluate(s); f != nil {
		t.Errorf("expected nil finding for normal pressure, got %+v", f)
	}
}

func TestRuleDiskFreeHigh(t *testing.T) {
	r := &analyzer.RuleDiskFree{}
	s := makeSample()
	s.Disk.RootTotalBytes = 100 * 1024 * 1024 * 1024
	s.Disk.RootFreeBytes = 2 * 1024 * 1024 * 1024 // 2% free
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding for critically low disk space")
	}
	if f.RuleID != "disk_free_critical" {
		t.Errorf("RuleID: got %q, want disk_free_critical", f.RuleID)
	}
}

func TestRuleDiskFreeLow(t *testing.T) {
	r := &analyzer.RuleDiskFree{}
	s := makeSample()
	s.Disk.RootTotalBytes = 100 * 1024 * 1024 * 1024
	s.Disk.RootFreeBytes = 10 * 1024 * 1024 * 1024 // 10% free
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding for low disk space")
	}
	if f.RuleID != "disk_free_low" {
		t.Errorf("RuleID: got %q, want disk_free_low", f.RuleID)
	}
}

func TestRuleDiskFreeOK(t *testing.T) {
	r := &analyzer.RuleDiskFree{}
	s := makeSample()
	s.Disk.RootTotalBytes = 100 * 1024 * 1024 * 1024
	s.Disk.RootFreeBytes = 50 * 1024 * 1024 * 1024 // 50% free
	if f := r.Evaluate(s); f != nil {
		t.Errorf("expected nil finding for healthy disk space, got %+v", f)
	}
}

func TestRuleThermalThrottling(t *testing.T) {
	r := &analyzer.RuleThermal{}
	s := makeSample()
	s.Thermal.ThrottlingSuspected = true
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.RuleID != "thermal_throttling" {
		t.Errorf("RuleID: got %q, want thermal_throttling", f.RuleID)
	}
	if f.Severity != model.SeverityHigh {
		t.Errorf("Severity: got %q", f.Severity)
	}
}

func TestRuleThermalHighTemp(t *testing.T) {
	r := &analyzer.RuleThermal{}
	s := makeSample()
	temp := 95.0
	s.Thermal.CPUTempC = &temp
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.RuleID != "thermal_high_temp" {
		t.Errorf("RuleID: got %q, want thermal_high_temp", f.RuleID)
	}
}

func TestRulePowerLowBattery(t *testing.T) {
	r := &analyzer.RulePower{}
	s := makeSample()
	s.Power.OnAC = false
	s.Power.BatteryPct = 15
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.RuleID != "battery_low" {
		t.Errorf("RuleID: got %q, want battery_low", f.RuleID)
	}
}

func TestRuleHeavyProcess(t *testing.T) {
	r := &analyzer.RuleHeavyProcess{}
	s := makeSample()
	s.CPU.TopCPUProcesses = []model.ProcessStat{
		{PID: 100, Command: "heavyapp", CPUPercent: 95.0, User: "user"},
	}
	f := r.Evaluate(s)
	if f == nil {
		t.Fatal("expected a finding")
	}
	if f.RuleID != "heavy_process" {
		t.Errorf("RuleID: got %q, want heavy_process", f.RuleID)
	}
}

func TestRollup(t *testing.T) {
	meta := model.SessionMeta{SessionID: "test-001"}
	samples := []*model.Sample{
		{CPU: model.CPUStats{Load1: 2.5}},
		{CPU: model.CPUStats{Load1: 4.0}},
		{CPU: model.CPUStats{Load1: 1.0}},
	}
	summary := analyzer.Rollup(meta, samples, nil)
	if summary.PeakLoad1 != 4.0 {
		t.Errorf("PeakLoad1: got %f, want 4.0", summary.PeakLoad1)
	}
	if summary.SampleCount != 3 {
		t.Errorf("SampleCount: got %d, want 3", summary.SampleCount)
	}
}
