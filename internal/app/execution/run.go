package execution

import (
	"context"
	"errors"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func (s *Service) RunAttempt(ctx context.Context, executionID, runnerName, provider string, environment coreexecution.ExecutionEnvironment, lease coreexecution.Lease, runner ports.ExecutionRunner) (coreexecution.Outcome, error) {
	if runner == nil {
		return coreexecution.Outcome{}, errors.New("execution runner is required")
	}
	attempt, err := s.StartAttempt(ctx, executionID, runnerName, provider, environment, lease)
	if err != nil {
		return coreexecution.Outcome{}, err
	}
	outcome, runErr := runner.Run(ctx, attempt)
	status := coreexecution.AttemptSucceeded
	if errors.Is(runErr, context.Canceled) {
		status = coreexecution.AttemptCancelled
	} else if runErr != nil {
		status = coreexecution.AttemptFailed
		outcome.Error = runErr.Error()
	}
	if err := s.FinishAttempt(context.WithoutCancel(ctx), attempt, status, outcome, lease); err != nil {
		return outcome, err
	}
	return outcome, runErr
}
