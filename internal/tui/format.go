package tui

import "fmt"

// FormatBytes formats a byte count as a human-readable string.
func FormatBytes(b uint64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case b >= GB:
		return fmt.Sprintf("%.1f GB", float64(b)/GB)
	case b >= MB:
		return fmt.Sprintf("%.1f MB", float64(b)/MB)
	case b >= KB:
		return fmt.Sprintf("%.1f KB", float64(b)/KB)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// FormatPct formats a float as a percentage string.
func FormatPct(v float64) string {
	return fmt.Sprintf("%.1f%%", v)
}

// FormatLoad formats a load average value.
func FormatLoad(v float64) string {
	return fmt.Sprintf("%.2f", v)
}

// PressureColor returns a hex color string for the given memory pressure level.
func PressureColor(pressure string) string {
	switch pressure {
	case "critical":
		return "#FF4466"
	case "warn":
		return "#FFAA00"
	default:
		return "#00CC88"
	}
}

// BarGraph renders a simple ASCII bar graph of value/max scaled to width characters.
func BarGraph(value, max float64, width int) string {
	if max <= 0 {
		return ""
	}
	filled := int(value / max * float64(width))
	if filled > width {
		filled = width
	}
	bar := ""
	for i := 0; i < width; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}
	return bar
}
