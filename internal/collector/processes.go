package collector

import (
	"context"
	"fmt"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/parser"
	"github.com/tiroq/macdiag/internal/runner"
)

func collectProcesses(ctx context.Context, r runner.Runner) ([]model.ProcessStat, error) {
	out, err := r.Run(ctx, "ps", "aux")
	if err != nil {
		return nil, fmt.Errorf("processes/ps: %w", err)
	}
	res, err := parser.ParsePS(out)
	if err != nil {
		return nil, fmt.Errorf("processes/ps parse: %w", err)
	}
	return res.Processes, nil
}
