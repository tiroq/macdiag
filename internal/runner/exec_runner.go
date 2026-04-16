package runner

import (
	"context"
	"os/exec"
)

// ExecRunner runs commands via os/exec.
type ExecRunner struct{}

func New() *ExecRunner { return &ExecRunner{} }

func (r *ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}
