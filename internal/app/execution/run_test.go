package execution

import (
	"context"
	"testing"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
)

type runnerFunc func(context.Context, coreexecution.Attempt) (coreexecution.Outcome, error)

func (f runnerFunc) Run(ctx context.Context, attempt coreexecution.Attempt) (coreexecution.Outcome, error) {
	return f(ctx, attempt)
}

func TestRunAttemptRequiresRunner(t *testing.T) {
	service := &Service{}
	_, err := service.RunAttempt(context.Background(), "execution", "local", "", coreexecution.ExecutionEnvironment{}, coreexecution.Lease{}, nil)
	if err == nil {
		t.Fatal("expected runner validation error")
	}
}
