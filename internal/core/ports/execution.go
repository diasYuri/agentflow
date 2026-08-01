package ports

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/core/execution"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ExecutionStore interface {
	CreateExecution(ctx context.Context, value execution.Execution) error
	GetExecution(ctx context.Context, scope coreworkspace.Context, id string) (execution.Execution, error)
	ListExecutions(ctx context.Context, scope coreworkspace.Context, cursor string, limit int) ([]execution.Execution, string, error)
	ListAttempts(ctx context.Context, scope coreworkspace.Context, executionID string) ([]execution.Attempt, error)
	AcquireLease(ctx context.Context, executionID, owner string, ttl time.Duration, capacity execution.Capacity, now time.Time) (execution.Lease, error)
	RenewLease(ctx context.Context, lease execution.Lease, ttl time.Duration, now time.Time) (execution.Lease, error)
	StartAttempt(ctx context.Context, value execution.Attempt, lease execution.Lease) (execution.Attempt, error)
	SaveExecutionCheckpoint(ctx context.Context, executionID string, checkpoint execution.CheckpointReference, lease execution.Lease, now time.Time) error
	FinishAttempt(ctx context.Context, value execution.Attempt, executionStatus execution.Status, lease execution.Lease, event execution.Event) error
	FinalizeExecution(ctx context.Context, scope coreworkspace.Context, executionID string, status execution.Status, event execution.Event) error
	RequestExecutionStatus(ctx context.Context, scope coreworkspace.Context, executionID string, status execution.Status, now time.Time) error
	ReconcileExpired(ctx context.Context, now time.Time) ([]execution.Execution, error)
	ReadEvents(ctx context.Context, scope coreworkspace.Context, executionID string, afterID int64, limit int) ([]execution.Event, error)
	ReadOutbox(ctx context.Context, consumer string, limit int) ([]execution.Event, error)
	AcknowledgeOutbox(ctx context.Context, consumer string, eventID int64, now time.Time) error
}

type ExecutionRunner interface {
	Run(context.Context, execution.Attempt) (execution.Outcome, error)
}
