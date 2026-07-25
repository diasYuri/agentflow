package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sync/semaphore"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestShouldCoverExecuteWorkingDirectoryBranches(t *testing.T) {
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "wd-flow",
		Nodes: []coreworkflow.NodeSpec{{
			ID:   "noop",
			Kind: coreworkflow.NodeKindNoop,
		}},
	})

	t.Run("uses_the_current_working_directory_when_request_working_dir_is_empty", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)

		result, err := Execute(context.Background(), executor.svc, ExecutionRequest{
			RunID:      "run-wd-success",
			Plan:       plan,
			WorkingDir: "",
		})
		if err != nil {
			t.Fatalf("expected execute to succeed, got %v", err)
		}
		if result.Status != corerun.RunSuccess {
			t.Fatalf("expected success status, got %#v", result)
		}
		if len(repo.createdRuns) != 1 {
			t.Fatalf("expected one run to be created, got %#v", repo.createdRuns)
		}
		if got := repo.savedCheckpoints[0].Cursor; got != 0 {
			t.Fatalf("expected initial checkpoint at cursor 0, got %d", got)
		}
	})

	// The os.Getwd failure branch is not reliable to trigger in this test
	// environment because the runtime may still resolve the cwd after chdir.
}

func TestShouldReturnCancelledWhenExecuteContextIsCancelled(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "cancel-flow",
		Nodes: []coreworkflow.NodeSpec{{
			ID:   "noop",
			Kind: coreworkflow.NodeKindNoop,
		}},
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := Execute(ctx, executor.svc, ExecutionRequest{
		RunID:      "run-cancelled",
		Plan:       plan,
		WorkingDir: filepath.Join(t.TempDir(), "workspace"),
	})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation error, got result=%#v err=%v", result, err)
	}
	if result.Status != corerun.RunCancelled {
		t.Fatalf("expected cancelled result, got %#v", result)
	}
}

func TestShouldReturnErrorWhenRunCreatedEventCannotBeEmitted(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{emitFn: func(ctx context.Context, event corerun.Event) error {
		if event.Type == "run.created" {
			return errors.New("emit failed")
		}
		return nil
	}}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "emit-flow",
		Nodes: []coreworkflow.NodeSpec{{
			ID:   "noop",
			Kind: coreworkflow.NodeKindNoop,
		}},
	})

	_, err := Execute(context.Background(), executor.svc, ExecutionRequest{
		RunID:      "run-emit-failure",
		Plan:       plan,
		WorkingDir: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "emit failed") {
		t.Fatalf("expected event emission error, got %v", err)
	}
	if len(repo.savedCheckpoints) != 0 {
		t.Fatalf("expected execution to stop before checkpointing, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldReturnWorkingDirectoryErrorWhenGetwdFails(t *testing.T) {
	origWD, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("resolve original working directory: %v", err)
	}
	t.Cleanup(func() {
		if chdirErr := os.Chdir(origWD); chdirErr != nil {
			t.Errorf("restore working directory: %v", chdirErr)
		}
	})

	deepRoot := t.TempDir()
	if err := os.Chdir(deepRoot); err != nil {
		t.Fatalf("change to temp root: %v", err)
	}
	for i := 0; i < 1200; i++ {
		if err := os.Mkdir("a", 0o755); err != nil {
			t.Fatalf("create nested directory %d: %v", i, err)
		}
		if err := os.Chdir("a"); err != nil {
			t.Fatalf("enter nested directory %d: %v", i, err)
		}
	}

	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "cwd-error",
		Nodes: []coreworkflow.NodeSpec{{
			ID:   "noop",
			Kind: coreworkflow.NodeKindNoop,
		}},
	})

	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{
		RunID: "cwd-error-run",
		Plan:  plan,
	})
	if err == nil || !strings.Contains(err.Error(), "unable to determine working directory") {
		t.Fatalf("expected working directory error, got result=%#v err=%v", result, err)
	}
}

func TestShouldReturnWaitingApprovalSentinelWhenApprovalBranchIsForcedToFallThrough(t *testing.T) {
	original := errRunWaitingApproval
	errRunWaitingApproval = nil
	t.Cleanup(func() {
		errRunWaitingApproval = original
	})

	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "approval-fallthrough"},
		Order:    []string{"gate"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"gate": {Spec: coreworkflow.NodeSpec{ID: "gate", Kind: coreworkflow.NodeKindApproval, Message: "Approve approval-fallthrough?"}},
		},
	}
	state := newExecutionState("approval-fallthrough", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)

	if err := executor.executeNodes(context.Background(), state, plan, 0); err != nil {
		t.Fatalf("expected nil sentinel when approval sentinel is cleared, got %v", err)
	}
}
