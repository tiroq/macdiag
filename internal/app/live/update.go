package live

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/tiroq/macdiag/internal/model"
)

type tickMsg time.Time

type sampleMsg struct {
	sample   *model.Sample
	findings []model.Finding
}

func tick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func doCollect(m AppModel) tea.Cmd {
	c := m.col
	a := m.ana
	return func() tea.Msg {
		s, _ := c.Collect(context.Background())
		findings := a.Analyze(s)
		return sampleMsg{sample: s, findings: findings}
	}
}

// Init starts an immediate collection.
func (m AppModel) Init() tea.Cmd {
	return doCollect(m)
}

// Update handles messages and returns the updated model and next command.
func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case tickMsg:
		return m, doCollect(m)
	case sampleMsg:
		m.sample = msg.sample
		m.findings = msg.findings
		m.lastUpdate = time.Now()
		return m, tick(m.interval)
	}
	return m, nil
}
