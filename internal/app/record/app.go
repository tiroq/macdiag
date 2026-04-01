package record

import (
"context"
"fmt"
"os"
"path/filepath"
"time"

"github.com/tiroq/macdiag/internal/analyzer"
"github.com/tiroq/macdiag/internal/collector"
"github.com/tiroq/macdiag/internal/model"
"github.com/tiroq/macdiag/internal/runner"
"github.com/tiroq/macdiag/internal/store"
)

// Options configures a record run.
type Options struct {
Duration   time.Duration
Interval   time.Duration
SessionDir string
}

// Run records diagnostic samples for opts.Duration at opts.Interval and returns
// a session summary. The caller may choose to export it.
func Run(ctx context.Context, opts Options) (*model.SessionSummary, error) {
baseDir := resolveBaseDir(opts.SessionDir)

ss, err := store.NewSessionStore(baseDir)
if err != nil {
return nil, fmt.Errorf("record: create store: %w", err)
}

sessionID := store.GenerateSessionID()
meta := model.SessionMeta{
SessionID:   sessionID,
StartTime:   time.Now(),
Interval:    opts.Interval.String(),
CommandMode: "record",
}
sessionDir, err := ss.NewSession(meta)
if err != nil {
return nil, fmt.Errorf("record: create session: %w", err)
}

r := runner.New()
c := collector.New(r)
a := analyzer.New()

fmt.Printf("Recording to: %s\n", sessionDir)
fmt.Printf("Duration: %s | Interval: %s\n", opts.Duration, opts.Interval)

deadline := time.Now().Add(opts.Duration)
ticker := time.NewTicker(opts.Interval)
defer ticker.Stop()

var samples []*model.Sample
var allFindings []model.Finding

loop:
for {
select {
case <-ctx.Done():
break loop
case t := <-ticker.C:
s, _ := c.Collect(ctx)
findings := a.Analyze(s)
samples = append(samples, s)
allFindings = append(allFindings, findings...)
if err2 := ss.AppendSample(sessionDir, s); err2 != nil {
fmt.Fprintf(os.Stderr, "warning: append sample: %v\n", err2)
}
fmt.Printf("\r[%s] samples: %d", t.Format("15:04:05"), len(samples))
if time.Now().After(deadline) {
break loop
}
}
}

fmt.Println()
meta.EndTime = time.Now()
if len(samples) > 0 {
meta.Host = samples[0].Host.Hostname
meta.Model = samples[0].Host.Model
meta.OSVersion = samples[0].Host.OSVersion
}

summary := analyzer.Rollup(meta, samples, dedupeFindings(allFindings))
return &summary, nil
}

func resolveBaseDir(dir string) string {
if dir != "" {
return dir
}
home, err := os.UserHomeDir()
if err != nil {
home = "."
}
return filepath.Join(home, ".macdiag", "sessions")
}

func dedupeFindings(findings []model.Finding) []model.Finding {
seen := make(map[string]bool)
var out []model.Finding
for _, f := range findings {
if !seen[f.RuleID] {
seen[f.RuleID] = true
out = append(out, f)
}
}
return out
}
