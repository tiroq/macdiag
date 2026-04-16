package export

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tiroq/macdiag/internal/analyzer"
	exportpkg "github.com/tiroq/macdiag/internal/export"
	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/store"
)

// Options configures an export run.
type Options struct {
	SessionID  string
	Format     string // "markdown" or "json"
	OutputPath string
	SessionDir string
}

// Run exports a recorded session to a file.
func Run(opts Options) error {
	baseDir := store.ResolveSessionDir(opts.SessionDir)

	ss, err := store.NewSessionStore(baseDir)
	if err != nil {
		return fmt.Errorf("export: create store: %w", err)
	}

	sessions, err := ss.ListSessions()
	if err != nil {
		return fmt.Errorf("export: list sessions: %w", err)
	}

	sessionID := opts.SessionID
	if sessionID == "" {
		if len(sessions) == 0 {
			return fmt.Errorf("export: no sessions found in %s", baseDir)
		}
		sessionID = sessions[len(sessions)-1].SessionID
	}

	sessionDir := filepath.Join(baseDir, sessionID)
	samples, err := ss.LoadSamples(sessionDir)
	if err != nil {
		return fmt.Errorf("export: load samples for session %s: %w", sessionID, err)
	}

	var meta model.SessionMeta
	for _, s := range sessions {
		if s.SessionID == sessionID {
			meta = s
			break
		}
	}

	a := analyzer.New()
	var allFindings []model.Finding
	for _, s := range samples {
		allFindings = append(allFindings, a.Analyze(s)...)
	}
	summary := analyzer.Rollup(meta, samples, analyzer.DedupeFindings(allFindings))

	outPath := opts.OutputPath
	if outPath == "" {
		switch opts.Format {
		case "json":
			outPath = sessionID + ".json"
		default:
			outPath = sessionID + ".md"
		}
	}

	f, err := os.Create(outPath)
	if err != nil {
		return fmt.Errorf("export: create output file %s: %w", outPath, err)
	}
	defer f.Close()

	switch opts.Format {
	case "json":
		return exportpkg.WriteJSON(f, summary)
	default:
		return exportpkg.WriteMarkdown(f, summary)
	}
}
