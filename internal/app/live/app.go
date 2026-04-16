package live

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/tiroq/macdiag/internal/analyzer"
	"github.com/tiroq/macdiag/internal/collector"
	"github.com/tiroq/macdiag/internal/runner"
)

// Run starts the live Bubble Tea TUI with the given refresh interval.
func Run(interval time.Duration) error {
	r := runner.New()
	c := collector.New(r)
	a := analyzer.New()
	m := AppModel{
		interval: interval,
		width:    80,
		height:   24,
		col:      c,
		ana:      a,
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
