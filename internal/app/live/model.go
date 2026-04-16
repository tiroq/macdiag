package live

import (
	"time"

	"github.com/tiroq/macdiag/internal/analyzer"
	"github.com/tiroq/macdiag/internal/collector"
	"github.com/tiroq/macdiag/internal/model"
)

// AppModel is the Bubble Tea model for the live monitor.
type AppModel struct {
	width      int
	height     int
	sample     *model.Sample
	findings   []model.Finding
	lastUpdate time.Time
	interval   time.Duration
	quitting   bool
	col        *collector.MultiCollector
	ana        *analyzer.Analyzer
}
