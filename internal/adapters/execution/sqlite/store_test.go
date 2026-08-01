package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	storeadapter "github.com/diasYuri/agentflow/internal/adapters/execution/sqlite"
	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestStoreFencesStaleAttemptAndPublishesDurableEvents(t *testing.T) {
	ctx := context.Background()
	store, err := storeadapter.Open(ctx, t.TempDir()+"/execution.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	ids := 0
	service, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("id-%d", ids)
	}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.Enqueue(ctx, coreexecution.Execution{
		Workspace:   coreworkspace.Context{WorkspaceID: coreworkspace.DefaultWorkspaceID},
		TargetKind:  coreexecution.TargetWorkflow,
		RunID:       "run-1",
		Environment: coreexecution.ExecutionEnvironment{WorkingDir: t.TempDir(), Egress: coreexecution.EgressDenied},
	})
	if err != nil {
		t.Fatal(err)
	}
	firstLease, err := service.Claim(ctx, value.ID, "worker-a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.StartAttempt(ctx, value.ID, "local", "fake", value.Environment, firstLease)
	if err != nil {
		t.Fatal(err)
	}
	if first.Number != 1 {
		t.Fatalf("first attempt number = %d, want 1", first.Number)
	}
	if err := service.Checkpoint(ctx, value.ID, coreexecution.CheckpointReference{ID: "checkpoint-1", Version: 1}, firstLease); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	secondLease, err := service.Claim(ctx, value.ID, "worker-b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if secondLease.FencingToken <= firstLease.FencingToken {
		t.Fatalf("new fencing token = %d, want > %d", secondLease.FencingToken, firstLease.FencingToken)
	}
	now = now.Add(time.Second)
	if err := service.FinishAttempt(ctx, first, coreexecution.AttemptSucceeded, coreexecution.Outcome{}, firstLease); !errors.Is(err, coreexecution.ErrLeaseLost) {
		t.Fatalf("stale finish error = %v, want ErrLeaseLost", err)
	}
	second, err := service.StartAttempt(ctx, value.ID, "local", "fake", value.Environment, secondLease)
	if err != nil {
		t.Fatal(err)
	}
	if second.Number != 2 {
		t.Fatalf("second attempt number = %d, want 2", second.Number)
	}
	if err := service.FinishAttempt(ctx, second, coreexecution.AttemptSucceeded, coreexecution.Outcome{ResultRef: "artifacts/result.json"}, secondLease); err != nil {
		t.Fatal(err)
	}
	stored, err := service.Get(ctx, value.Workspace, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusSucceeded {
		t.Fatalf("execution status = %s, want succeeded", stored.Status)
	}
	if stored.Checkpoint == nil || stored.Checkpoint.ID != "checkpoint-1" {
		t.Fatalf("checkpoint = %#v, want persisted reference", stored.Checkpoint)
	}
	attempts, err := service.Attempts(ctx, value.Workspace, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 || attempts[0].Status != coreexecution.AttemptLost || attempts[1].Status != coreexecution.AttemptSucceeded {
		t.Fatalf("attempt audit = %#v, want lost then succeeded", attempts)
	}
	events, err := store.ReadEvents(ctx, value.Workspace, value.ID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 6 {
		t.Fatalf("events = %#v, want six durable lifecycle events", events)
	}
	pending, err := store.ReadOutbox(ctx, "events-publisher", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 6 {
		t.Fatalf("pending outbox events = %#v, want six", pending)
	}
	if err := store.AcknowledgeOutbox(ctx, "events-publisher", pending[1].ID, now); err != nil {
		t.Fatal(err)
	}
	pending, err = store.ReadOutbox(ctx, "events-publisher", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 4 || pending[0].ID <= events[1].ID {
		t.Fatalf("outbox cursor did not advance: %#v", pending)
	}
}

func TestReconcileExpiredLeasePausesExecutionAndMarksAttemptLost(t *testing.T) {
	ctx := context.Background()
	store, err := storeadapter.Open(ctx, t.TempDir()+"/execution.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	service, err := executionapp.NewService(store, func() string { return fmt.Sprintf("id-%d", now.UnixNano()) }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	value, err := service.Enqueue(ctx, coreexecution.Execution{Workspace: coreworkspace.Context{}, TargetKind: coreexecution.TargetAgent, TaskID: "task-1", Environment: coreexecution.ExecutionEnvironment{WorkingDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := service.Claim(ctx, value.ID, "worker", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartAttempt(ctx, value.ID, "local", "", value.Environment, lease); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	reconciled, err := service.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(reconciled) != 1 || reconciled[0].Status != coreexecution.StatusPaused {
		t.Fatalf("reconciled = %#v, want one paused execution", reconciled)
	}
	otherWorkspace := coreworkspace.Context{WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	if err := service.Resume(ctx, otherWorkspace, value.ID); !errors.Is(err, coreexecution.ErrNotFound) {
		t.Fatalf("cross-workspace resume error = %v, want ErrNotFound", err)
	}
	if err := service.Resume(ctx, value.Workspace, value.ID); err != nil {
		t.Fatal(err)
	}
	resumed, err := service.Get(ctx, coreworkspace.Context{}, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != coreexecution.StatusQueued {
		t.Fatalf("resumed status = %s, want queued", resumed.Status)
	}
}

func TestClaimWithCapacityScopesConcurrencyToWorkspace(t *testing.T) {
	ctx := context.Background()
	store, err := storeadapter.Open(ctx, t.TempDir()+"/execution.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	service, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("id-%d", ids)
	}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Enqueue(ctx, coreexecution.Execution{Workspace: coreworkspace.Context{}, TargetKind: coreexecution.TargetAgent, TaskID: "first", Environment: coreexecution.ExecutionEnvironment{WorkingDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Enqueue(ctx, coreexecution.Execution{Workspace: coreworkspace.Context{}, TargetKind: coreexecution.TargetAgent, TaskID: "second", Environment: coreexecution.ExecutionEnvironment{WorkingDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ClaimWithCapacity(ctx, first.ID, "worker-a", time.Minute, coreexecution.Capacity{Workspace: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ClaimWithCapacity(ctx, second.ID, "worker-b", time.Minute, coreexecution.Capacity{Workspace: 1}); !errors.Is(err, coreexecution.ErrCapacityExhausted) {
		t.Fatalf("capacity error = %v, want ErrCapacityExhausted", err)
	}
}

func TestFinalizeExecutionClosesRunningAttempts(t *testing.T) {
	ctx := context.Background()
	store, err := storeadapter.Open(ctx, t.TempDir()+"/execution.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	service, err := executionapp.NewService(store, func() string { return "execution-1" }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	execution, err := service.Enqueue(ctx, coreexecution.Execution{Workspace: coreworkspace.Context{}, TargetKind: coreexecution.TargetAgent, TaskID: "task-1", Environment: coreexecution.ExecutionEnvironment{WorkingDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := service.Claim(ctx, execution.ID, "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartAttempt(ctx, execution.ID, "local", "fake", execution.Environment, lease); err != nil {
		t.Fatal(err)
	}
	if err := service.Fail(ctx, execution.Workspace, execution.ID, "daemon recovered execution"); err != nil {
		t.Fatal(err)
	}
	attempts, err := service.Attempts(ctx, execution.Workspace, execution.ID)
	if err != nil || len(attempts) != 1 || attempts[0].Status != coreexecution.AttemptLost || attempts[0].FinishedAt.IsZero() {
		t.Fatalf("attempts = %#v, err = %v", attempts, err)
	}
	stored, err := service.Get(ctx, execution.Workspace, execution.ID)
	if err != nil || stored.Status != coreexecution.StatusFailed {
		t.Fatalf("execution = %#v, err = %v", stored, err)
	}
}
