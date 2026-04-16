package tui

import "github.com/charmbracelet/lipgloss"

var (
	HeaderStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#7D56F4")).
			PaddingBottom(1)

	TitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#FFFFFF"))

	NormalStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#DDDDDD"))

	GoodStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#00CC88"))

	WarnStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FFAA00"))

	ErrorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#FF4466"))

	DimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#666666"))

	BorderStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("#444444")).
			Padding(0, 1)

	SectionStyle = lipgloss.NewStyle().
			MarginBottom(1)
)

// SeverityStyle returns a lipgloss style appropriate for the given severity.
func SeverityStyle(severity string) lipgloss.Style {
	switch severity {
	case "HIGH":
		return ErrorStyle
	case "MEDIUM":
		return WarnStyle
	case "LOW":
		return NormalStyle
	default:
		return DimStyle
	}
}
