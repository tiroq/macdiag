package live

import (
	"fmt"

	"github.com/tiroq/macdiag/internal/tui"
)

// View renders the live monitor screen.
func (m AppModel) View() string {
	if m.quitting {
		return "Bye!\n"
	}

	width := m.width
	if width < 40 {
		width = 80
	}

	main := tui.RenderSampleSummary(m.sample, width)
	findings := tui.RenderFindings(m.findings, width)
	footer := tui.DimStyle.Render(fmt.Sprintf("Press q to quit | Updated: %s",
		m.lastUpdate.Format("15:04:05")))

	return main + "\n" + findings + "\n" + footer
}
