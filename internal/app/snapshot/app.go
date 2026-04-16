package snapshot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/tiroq/macdiag/internal/analyzer"
	"github.com/tiroq/macdiag/internal/collector"
	"github.com/tiroq/macdiag/internal/runner"
	"github.com/tiroq/macdiag/internal/tui"
)

// Options configures a snapshot run.
type Options struct {
	JSONOut bool
	Output  io.Writer
}

// Run collects a single sample and prints it to stdout (or opts.Output).
func Run(ctx context.Context, opts Options) error {
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}

	r := runner.New()
	c := collector.New(r)
	a := analyzer.New()

	s, _ := c.Collect(ctx)
	findings := a.Analyze(s)

	if opts.JSONOut {
		data, err := json.MarshalIndent(map[string]any{
			"sample":   s,
			"findings": findings,
		}, "", "  ")
		if err != nil {
			return fmt.Errorf("snapshot: marshal: %w", err)
		}
		fmt.Fprintln(out, string(data))
		return nil
	}

	fmt.Fprintln(out, tui.RenderSampleSummary(s, 80))
	fmt.Fprintln(out, tui.RenderFindings(findings, 80))
	return nil
}
