package local

import (
	"context"
	"fmt"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
)

type RunFunc func(context.Context, coreexecution.Attempt) (coreexecution.Outcome, error)

type Runner struct {
	run RunFunc
}

func New(run RunFunc) (*Runner, error) {
	if run == nil {
		return nil, fmt.Errorf("local execution function is required")
	}
	return &Runner{run: run}, nil
}

func (r *Runner) Run(ctx context.Context, attempt coreexecution.Attempt) (coreexecution.Outcome, error) {
	if err := attempt.Environment.Validate(); err != nil {
		return coreexecution.Outcome{}, err
	}
	return r.run(ctx, attempt)
}
