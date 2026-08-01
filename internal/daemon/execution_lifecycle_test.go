package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	executionsqlite "github.com/diasYuri/agentflow/internal/adapters/execution/sqlite"
	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

func TestWorkflowLifecycleCreatesAndPausesFencedExecution(t *testing.T) {
	ctx := context.Background()
	store, err := executionsqlite.Open(ctx, t.TempDir()+"/agentflow.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	executions, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("execution-%d", ids)
	}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Config{RunRoot: t.TempDir(), MaxConcurrentRuns: 1}, nil, nil)
	manager.SetExecutionService(executions)
	workingDir := t.TempDir()
	run, err := manager.StartWorkflow(RunWorkflowRequest{WorkflowRef: "missing-but-lazy.yaml", WorkingDir: workingDir})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := executions.Get(ctx, coreworkspaceContext(run), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusRunning {
		t.Fatalf("execution status = %s, want running", stored.Status)
	}
	if stored.Environment.WorkingDir != workingDir {
		t.Fatalf("execution working directory = %q, want %q", stored.Environment.WorkingDir, workingDir)
	}
	if _, err := manager.PauseWorkflow(run.ID); err != nil {
		t.Fatal(err)
	}
	stored, err = executions.Get(ctx, coreworkspaceContext(run), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusRunning {
		t.Fatalf("execution status before runtime pause = %s, want running", stored.Status)
	}
	manager.records[run.ID].service.finishExecution(runworkflow.RunResult{Status: corerun.RunPaused, RunDir: run.RunDir}, nil)
	stored, err = executions.Get(ctx, coreworkspaceContext(run), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusPaused || stored.Checkpoint == nil {
		t.Fatalf("execution status after runtime pause = %#v, want paused with checkpoint", stored)
	}
}

func TestRecoveredQueuedWorkflowBindsExecutionBeforePromotion(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "agentflow.sqlite")
	runs, err := OpenSQLiteRunStore(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runs.Close() })
	workingDir := t.TempDir()
	run := WorkflowRun{
		ID: "recovered-run", RunDir: filepath.Join(root, "runs", "recovered-run"), Status: corerun.RunQueued,
		Request: &RunWorkflowRequest{WorkflowRef: "recovered.yaml", WorkingDir: workingDir, RunRoot: filepath.Join(root, "runs")},
	}
	if err := runs.UpsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	executionStore, err := executionsqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = executionStore.Close() })
	executions, err := executionapp.NewService(executionStore, func() string { return "attempt-1" }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManagerWithStoreAndExecutionService(Config{RunRoot: filepath.Join(root, "runs")}, nil, nil, runs, executions)
	record := manager.records[run.ID]
	if record == nil || record.service == nil || record.service.execution == nil {
		t.Fatalf("recovered record = %#v, want execution-bound service", record)
	}
	stored, err := executions.Get(ctx, coreworkspaceContext(record.run), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusRunning || stored.Environment.WorkingDir != workingDir {
		t.Fatalf("recovered execution = %#v", stored)
	}
}

func TestRecoveredRunningWorkflowFinalizesExecutionLease(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	dbPath := filepath.Join(root, "agentflow.sqlite")
	runs, err := OpenSQLiteRunStore(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runs.Close() })
	workingDir := t.TempDir()
	run := WorkflowRun{
		ID: "interrupted-run", RunDir: filepath.Join(root, "runs", "interrupted-run"), Status: corerun.RunRunning,
		Request: &RunWorkflowRequest{WorkflowRef: "interrupted.yaml", WorkingDir: workingDir, RunRoot: filepath.Join(root, "runs")},
	}
	if err := runs.UpsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	executionStore, err := executionsqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = executionStore.Close() })
	executions, err := executionapp.NewService(executionStore, func() string { return "attempt-1" }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executions.Enqueue(ctx, coreexecution.Execution{ID: run.ID, Workspace: coreworkspaceContext(run), TargetKind: coreexecution.TargetWorkflow, RunID: run.ID, Environment: workflowExecutionEnvironment(run)}); err != nil {
		t.Fatal(err)
	}
	lease, err := executions.Claim(ctx, run.ID, "previous-daemon", workflowExecutionLeaseTTL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executions.StartAttempt(ctx, run.ID, "workflow", "", workflowExecutionEnvironment(run), lease); err != nil {
		t.Fatal(err)
	}
	manager := NewManagerWithStoreAndExecutionService(Config{RunRoot: filepath.Join(root, "runs")}, nil, nil, runs, executions)
	loaded, ok := manager.WorkflowStatus(run.ID)
	if !ok || loaded.Status != corerun.RunFailed {
		t.Fatalf("recovered workflow = %#v, present=%v", loaded, ok)
	}
	stored, err := executions.Get(ctx, coreworkspaceContext(run), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusFailed {
		t.Fatalf("recovered execution status = %s, want failed", stored.Status)
	}
	if _, err := executions.ClaimWithCapacity(ctx, run.ID, "new-daemon", workflowExecutionLeaseTTL, coreexecution.Capacity{Workspace: 1}); err == nil {
		t.Fatal("terminal execution must not be claimable")
	}
	if _, err := executions.Enqueue(ctx, coreexecution.Execution{ID: "next-run", Workspace: coreworkspaceContext(run), TargetKind: coreexecution.TargetWorkflow, RunID: "next-run", Environment: workflowExecutionEnvironment(run)}); err != nil {
		t.Fatal(err)
	}
	if _, err := executions.ClaimWithCapacity(ctx, "next-run", "new-daemon", workflowExecutionLeaseTTL, coreexecution.Capacity{Workspace: 1}); err != nil {
		t.Fatalf("released recovered execution should not consume capacity: %v", err)
	}
}

func TestWorkflowCapacityExhaustionLeavesRunQueued(t *testing.T) {
	ctx := context.Background()
	store, err := executionsqlite.Open(ctx, t.TempDir()+"/agentflow.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	executions, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("execution-%d", ids)
	}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Config{RunRoot: t.TempDir(), MaxConcurrentRuns: 2, MaxConcurrentExecutionsPerWorkspace: 1}, nil, nil)
	manager.SetExecutionService(executions)
	if _, err := manager.StartWorkflow(RunWorkflowRequest{WorkflowRef: "first.yaml", WorkingDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	second, err := manager.StartWorkflow(RunWorkflowRequest{WorkflowRef: "second.yaml", WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != corerun.RunQueued {
		t.Fatalf("capacity-limited workflow status = %s, want queued", second.Status)
	}
	if record := manager.records[second.ID]; record == nil || record.run.Status != corerun.RunQueued {
		t.Fatalf("capacity-limited workflow record = %#v, want queued", record)
	}
}

func TestTerminalWorkflowRerunCreatesNewExecutionAttempt(t *testing.T) {
	ctx := context.Background()
	store, err := executionsqlite.Open(ctx, t.TempDir()+"/agentflow.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	executions, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("execution-%d", ids)
	}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Config{}, nil, nil)
	manager.SetExecutionService(executions)
	run := WorkflowRun{ID: "workflow-run", RunDir: t.TempDir(), Request: &RunWorkflowRequest{WorkflowRef: "rerun.yaml", WorkingDir: t.TempDir()}}
	if err := manager.createWorkflowExecution(&run); err != nil {
		t.Fatal(err)
	}
	first, err := manager.startWorkflowExecutionAttempt(&run)
	if err != nil {
		t.Fatal(err)
	}
	if err := executions.FinishAttempt(ctx, first.attempt, coreexecution.AttemptSucceeded, coreexecution.Outcome{}, first.currentLease()); err != nil {
		t.Fatal(err)
	}
	second, err := manager.startWorkflowExecutionAttempt(&run)
	if err != nil {
		t.Fatal(err)
	}
	if second == nil || second.attempt.ExecutionID == first.attempt.ExecutionID {
		t.Fatalf("rerun execution = %#v, want a new execution after %q", second, first.attempt.ExecutionID)
	}
	attempts, err := executions.Attempts(ctx, coreworkspaceContext(run), second.attempt.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 || attempts[0].Status != coreexecution.AttemptRunning {
		t.Fatalf("rerun attempts = %#v, want one active attempt", attempts)
	}
}

func TestRejectWorkflowFinalizesPausedExecution(t *testing.T) {
	ctx := context.Background()
	store, err := executionsqlite.Open(ctx, t.TempDir()+"/agentflow.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ids := 0
	executions, err := executionapp.NewService(store, func() string {
		ids++
		return fmt.Sprintf("execution-%d", ids)
	}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(Config{}, nil, nil)
	manager.SetExecutionService(executions)
	run := WorkflowRun{ID: "approval-run", RunDir: t.TempDir(), Status: corerun.RunWaitingApproval, Request: &RunWorkflowRequest{WorkflowRef: "approval.yaml", WorkingDir: t.TempDir()}}
	if err := manager.createWorkflowExecution(&run); err != nil {
		t.Fatal(err)
	}
	binding, err := manager.startWorkflowExecutionAttempt(&run)
	if err != nil {
		t.Fatal(err)
	}
	if err := executions.Pause(ctx, binding.scope, binding.attempt.ExecutionID); err != nil {
		t.Fatal(err)
	}
	addRunRecord(manager, run, nil)
	if _, err := manager.RejectWorkflow(run.ID, "rejected"); err != nil {
		t.Fatal(err)
	}
	stored, err := executions.Get(ctx, binding.scope, binding.attempt.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != coreexecution.StatusFailed {
		t.Fatalf("execution status after rejection = %s, want failed", stored.Status)
	}
}
