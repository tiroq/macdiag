package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/tiroq/macdiag/internal/model"
)

// RenderSampleSummary renders a text summary of a Sample for the terminal.
func RenderSampleSummary(s *model.Sample, width int) string {
	if s == nil {
		return DimStyle.Render("No data yet...")
	}

	var sb strings.Builder

	sb.WriteString(HeaderStyle.Render("macdiag — Live Monitor"))
	sb.WriteString("\n")

	// CPU
	sb.WriteString(TitleStyle.Render("CPU"))
	sb.WriteString("\n")
	loadBar := BarGraph(s.CPU.Load1, 8, 20)
	sb.WriteString(fmt.Sprintf("  Load 1m: %s %s  5m: %s  15m: %s\n",
		FormatLoad(s.CPU.Load1), loadBar,
		FormatLoad(s.CPU.Load5),
		FormatLoad(s.CPU.Load15),
	))
	if s.CPU.KernelTaskCPU > 0 {
		sb.WriteString(fmt.Sprintf("  kernel_task: %.1f%%\n", s.CPU.KernelTaskCPU))
	}

	// Memory
	sb.WriteString(TitleStyle.Render("Memory"))
	sb.WriteString("\n")
	pressureStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(PressureColor(s.Memory.Pressure)))
	sb.WriteString(fmt.Sprintf("  Used: %s / %s  Swap: %s\n",
		FormatBytes(s.Memory.UsedBytes),
		FormatBytes(s.Memory.TotalBytes),
		FormatBytes(s.Memory.SwapUsedBytes),
	))
	sb.WriteString(fmt.Sprintf("  Pressure: %s\n", pressureStyle.Render(s.Memory.Pressure)))

	// Disk
	sb.WriteString(TitleStyle.Render("Disk"))
	sb.WriteString("\n")
	if s.Disk.RootTotalBytes > 0 {
		freePct := float64(s.Disk.RootFreeBytes) / float64(s.Disk.RootTotalBytes) * 100
		sb.WriteString(fmt.Sprintf("  Free: %s / %s (%.1f%%)\n",
			FormatBytes(s.Disk.RootFreeBytes),
			FormatBytes(s.Disk.RootTotalBytes),
			freePct,
		))
	} else {
		sb.WriteString(fmt.Sprintf("  Free: %s\n", FormatBytes(s.Disk.RootFreeBytes)))
	}

	// Power
	sb.WriteString(TitleStyle.Render("Power"))
	sb.WriteString("\n")
	if s.Power.OnAC {
		sb.WriteString("  Source: AC Power\n")
	} else {
		sb.WriteString(fmt.Sprintf("  Battery: %.0f%%\n", s.Power.BatteryPct))
	}

	// Thermal
	if s.Thermal.CPUTempC != nil {
		sb.WriteString(TitleStyle.Render("Thermal"))
		sb.WriteString("\n")
		sb.WriteString(fmt.Sprintf("  CPU Temp: %.1f°C", *s.Thermal.CPUTempC))
		if s.Thermal.ThrottlingSuspected {
			sb.WriteString(" " + WarnStyle.Render("[THROTTLING]"))
		}
		sb.WriteString("\n")
	}

	// Collector errors
	if len(s.Errors) > 0 {
		sb.WriteString(DimStyle.Render(fmt.Sprintf("  [%d collector error(s) — run with --verbose to see]", len(s.Errors))))
		sb.WriteString("\n")
	}

	return sb.String()
}

// RenderFindings renders a list of findings for the terminal.
func RenderFindings(findings []model.Finding, _ int) string {
	if len(findings) == 0 {
		return GoodStyle.Render("✓ No issues detected")
	}
	var sb strings.Builder
	sb.WriteString(TitleStyle.Render("Findings"))
	sb.WriteString("\n")
	for _, f := range findings {
		style := SeverityStyle(f.Severity)
		sb.WriteString(fmt.Sprintf("  %s %s\n",
			style.Render(fmt.Sprintf("[%s]", f.Severity)),
			f.Title,
		))
		sb.WriteString(fmt.Sprintf("    %s\n", DimStyle.Render(f.Summary)))
	}
	return sb.String()
}
