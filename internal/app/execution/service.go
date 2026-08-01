package execution

import (
	"context"
	"fmt"
	"strings"
	"time"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type IDGenerator func() string
type Clock func() time.Time

type Service struct {
	store ports.ExecutionStore
	newID IDGenerator
	now   Clock
}

func NewService(store ports.ExecutionStore, newID IDGenerator, now Clock) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("execution store is required")
	}
	if newID == nil {
		return nil, fmt.Errorf("execution id generator is required")
	}
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, newID: newID, now: now}, nil
}

func (s *Service) Enqueue(ctx context.Context, value coreexecution.Execution) (coreexecution.Execution, error) {
	value.ID = strings.TrimSpace(value.ID)
	if value.ID == "" {
		value.ID = s.newID()
	}
	value.Workspace = value.Workspace.Normalize()
	value.Status = coreexecution.StatusQueued
	value.CreatedAt = s.now().UTC()
	value.UpdatedAt = value.CreatedAt
	value.Version = 1
	if err := value.Validate(); err != nil {
		return coreexecution.Execution{}, err
	}
	if err := s.store.CreateExecution(ctx, value); err != nil {
		return coreexecution.Execution{}, err
	}
	return value, nil
}

func (s *Service) Get(ctx context.Context, scope coreworkspace.Context, id string) (coreexecution.Execution, error) {
	if strings.TrimSpace(id) == "" {
		return coreexecution.Execution{}, fmt.Errorf("execution id is required")
	}
	return s.store.GetExecution(ctx, scope.Normalize(), id)
}

func (s *Service) List(ctx context.Context, scope coreworkspace.Context, cursor string, limit int) ([]coreexecution.Execution, string, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.store.ListExecutions(ctx, scope.Normalize(), cursor, limit)
}

func (s *Service) Attempts(ctx context.Context, scope coreworkspace.Context, executionID string) ([]coreexecution.Attempt, error) {
	if strings.TrimSpace(executionID) == "" {
		return nil, fmt.Errorf("execution id is required")
	}
	return s.store.ListAttempts(ctx, scope.Normalize(), executionID)
}

func (s *Service) Claim(ctx context.Context, executionID, worker string, ttl time.Duration) (coreexecution.Lease, error) {
	if strings.TrimSpace(executionID) == "" || strings.TrimSpace(worker) == "" {
		return coreexecution.Lease{}, fmt.Errorf("execution id and worker are required")
	}
	if ttl <= 0 {
		return coreexecution.Lease{}, fmt.Errorf("lease ttl must be positive")
	}
	return s.store.AcquireLease(ctx, executionID, worker, ttl, coreexecution.Capacity{}, s.now().UTC())
}

func (s *Service) ClaimWithCapacity(ctx context.Context, executionID, worker string, ttl time.Duration, capacity coreexecution.Capacity) (coreexecution.Lease, error) {
	if strings.TrimSpace(executionID) == "" || strings.TrimSpace(worker) == "" {
		return coreexecution.Lease{}, fmt.Errorf("execution id and worker are required")
	}
	if ttl <= 0 {
		return coreexecution.Lease{}, fmt.Errorf("lease ttl must be positive")
	}
	if err := capacity.Validate(); err != nil {
		return coreexecution.Lease{}, err
	}
	return s.store.AcquireLease(ctx, executionID, worker, ttl, capacity, s.now().UTC())
}

func (s *Service) Renew(ctx context.Context, lease coreexecution.Lease, ttl time.Duration) (coreexecution.Lease, error) {
	if ttl <= 0 {
		return coreexecution.Lease{}, fmt.Errorf("lease ttl must be positive")
	}
	return s.store.RenewLease(ctx, lease, ttl, s.now().UTC())
}

func (s *Service) StartAttempt(ctx context.Context, executionID, runner, provider string, environment coreexecution.ExecutionEnvironment, lease coreexecution.Lease) (coreexecution.Attempt, error) {
	if strings.TrimSpace(runner) == "" {
		return coreexecution.Attempt{}, fmt.Errorf("runner is required")
	}
	if err := environment.Validate(); err != nil {
		return coreexecution.Attempt{}, err
	}
	attempt := coreexecution.Attempt{
		ID:          s.newID(),
		ExecutionID: executionID,
		Status:      coreexecution.AttemptRunning,
		Provider:    provider,
		Runner:      runner,
		Environment: environment,
		LeaseToken:  lease.FencingToken,
		StartedAt:   s.now().UTC(),
	}
	return s.store.StartAttempt(ctx, attempt, lease)
}

func (s *Service) Checkpoint(ctx context.Context, executionID string, checkpoint coreexecution.CheckpointReference, lease coreexecution.Lease) error {
	if strings.TrimSpace(checkpoint.ID) == "" || checkpoint.Version <= 0 {
		return fmt.Errorf("checkpoint id and positive version are required")
	}
	if checkpoint.CreatedAt.IsZero() {
		checkpoint.CreatedAt = s.now().UTC()
	}
	return s.store.SaveExecutionCheckpoint(ctx, executionID, checkpoint, lease, s.now().UTC())
}

func (s *Service) FinishAttempt(ctx context.Context, attempt coreexecution.Attempt, status coreexecution.AttemptStatus, outcome coreexecution.Outcome, lease coreexecution.Lease) error {
	if status == coreexecution.AttemptRunning || !status.Terminal() {
		return fmt.Errorf("attempt must finish in a terminal status")
	}
	attempt.Status = status
	attempt.Outcome = outcome
	attempt.FinishedAt = s.now().UTC()
	executionStatus := coreexecution.StatusFailed
	if status == coreexecution.AttemptSucceeded {
		executionStatus = coreexecution.StatusSucceeded
	} else if status == coreexecution.AttemptCancelled {
		executionStatus = coreexecution.StatusCancelled
	}
	return s.store.FinishAttempt(ctx, attempt, executionStatus, lease, coreexecution.Event{
		ExecutionID: attempt.ExecutionID,
		AttemptID:   attempt.ID,
		Type:        "attempt.finished",
		OccurredAt:  attempt.FinishedAt,
		Data:        map[string]any{"status": status},
	})
}

func (s *Service) Fail(ctx context.Context, scope coreworkspace.Context, executionID, reason string) error {
	return s.store.FinalizeExecution(ctx, scope.Normalize(), executionID, coreexecution.StatusFailed, coreexecution.Event{
		ExecutionID: executionID,
		Type:        "execution.failed",
		OccurredAt:  s.now().UTC(),
		Data:        map[string]any{"error": reason},
	})
}

func (s *Service) Pause(ctx context.Context, scope coreworkspace.Context, executionID string) error {
	return s.store.RequestExecutionStatus(ctx, scope.Normalize(), executionID, coreexecution.StatusPaused, s.now().UTC())
}

func (s *Service) Resume(ctx context.Context, scope coreworkspace.Context, executionID string) error {
	return s.store.RequestExecutionStatus(ctx, scope.Normalize(), executionID, coreexecution.StatusQueued, s.now().UTC())
}

func (s *Service) Cancel(ctx context.Context, scope coreworkspace.Context, executionID string) error {
	return s.store.RequestExecutionStatus(ctx, scope.Normalize(), executionID, coreexecution.StatusCancelled, s.now().UTC())
}

func (s *Service) Reconcile(ctx context.Context) ([]coreexecution.Execution, error) {
	return s.store.ReconcileExpired(ctx, s.now().UTC())
}
