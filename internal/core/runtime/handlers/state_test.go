package handlers

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type recordingExtensionRunner struct {
	closed []string
}

func (r *recordingExtensionRunner) Run(_ context.Context, _ coreports.ExtensionRequest) (coreports.ExtensionResult, error) {
	return coreports.ExtensionResult{}, nil
}

func (r *recordingExtensionRunner) CloseRun(_ context.Context, runID string) error {
	r.closed = append(r.closed, runID)
	return nil
}

func TestShouldRecordMetricsAndRestoreState(t *testing.T) {
	state := newExecutionState(
		"run-1",
		coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "metrics", Execution: coreworkflow.ExecutionSpec{FailFast: ptrBool(false)}}},
		map[string]any{"input": "value"},
		map[string]any{"secret": "value"},
		corerun.NewSecretMasker(map[string]any{}),
		time.Unix(1, 0),
	)

	state.recordFirstError("")
	if got := state.firstError(); got != "" {
		t.Fatalf("expected empty first error, got %q", got)
	}
	state.recordFirstError("first failure")
	state.recordFirstError("second failure")
	if got := state.firstError(); got != "first failure" {
		t.Fatalf("expected first failure to win, got %q", got)
	}

	state.recordAgentUsage("anthropic", "sonnet", nil, 1.25)
	if got := state.agentUsage(); len(got) != 0 {
		t.Fatalf("expected nil usage to be ignored, got %#v", got)
	}
	state.recordAgentUsage("anthropic", "sonnet", &coreports.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7}, 1.25)
	if got := state.agentUsage(); len(got) != 1 || got[0].Provider != "anthropic" || got[0].TotalTokens != 7 {
		t.Fatalf("unexpected agent usage: %#v", got)
	}

	checkpointMetrics := corerun.CheckpointMetrics{
		AgentCalls: 2,
		BashCalls:  3,
		Retries:    4,
		NodeMetrics: map[string]corerun.NodeMetrics{
			"node-1": {
				NodeID:        "node-1",
				InstanceID:    "instance-1",
				DurationMS:    11,
				Attempts:      2,
				Retries:       1,
				BashCalls:     5,
				AgentCalls:    6,
				StdoutBytes:   7,
				StderrBytes:   8,
				ArtifactCount: 9,
				FirstError:    "node error",
			},
		},
		AgentUsage:    []corerun.AgentUsage{{Provider: "provider", Model: "model", InputTokens: 1, OutputTokens: 2, TotalTokens: 3, CostUSD: 4.5}},
		Timeline:      []corerun.TimelineEntry{{Timestamp: time.Unix(2, 0), Type: "run.started"}},
		ArtifactCount: 10,
		FirstError:    "checkpoint error",
	}
	state.restoreMetrics(checkpointMetrics)

	if got := state.agentCalls(); got != 2 {
		t.Fatalf("expected agent calls 2, got %d", got)
	}
	if got := state.bashCalls(); got != 3 {
		t.Fatalf("expected bash calls 3, got %d", got)
	}
	if got := state.retries(); got != 4 {
		t.Fatalf("expected retries 4, got %d", got)
	}
	if got := state.nodeMetricsMap(); !reflect.DeepEqual(got, checkpointMetrics.NodeMetrics) {
		t.Fatalf("unexpected node metrics: %#v", got)
	}
	if got := state.agentUsage(); !reflect.DeepEqual(got, checkpointMetrics.AgentUsage) {
		t.Fatalf("unexpected restored agent usage: %#v", got)
	}
	if got := state.timeline(); !reflect.DeepEqual(got, checkpointMetrics.Timeline) {
		t.Fatalf("unexpected restored timeline: %#v", got)
	}
	if got := state.artifactCount(); got != 10 {
		t.Fatalf("expected artifact count 10, got %d", got)
	}
	if got := state.firstError(); got != "checkpoint error" {
		t.Fatalf("expected restored first error, got %q", got)
	}

	if got := state.failFast(coreworkflow.NodeSpec{}); got {
		t.Fatal("expected workflow fail-fast override to be respected")
	}
}

func TestShouldSkipApprovalCheckpointForNestedState(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	root := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "approval"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	child := root.spawn(coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "child"}}, []string{"child"})

	if err := executor.saveApprovalCheckpoint(context.Background(), child, 1, corerun.ApprovalCheckpoint{NodeID: "gate", Message: "approve?"}); err != nil {
		t.Fatalf("save approval checkpoint: %v", err)
	}
	if len(repo.savedCheckpoints) != 0 {
		t.Fatalf("expected nested state to skip approval checkpoint, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldEvaluateAndPersistWorkflowOutputsAcrossAllBranches(t *testing.T) {
	t.Run("should_return_nil_when_workflow_has_no_outputs", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		if err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, coreworkflow.WorkflowSpec{Name: "outputs"}); err != nil {
			t.Fatalf("expected no outputs to skip persistence, got %v", err)
		}
	})

	t.Run("should_return_error_when_template_cannot_be_evaluated", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"bad": {Value: "${json(1)}"},
			},
		}

		err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow)
		if err == nil || !strings.Contains(err.Error(), "outputs.bad") {
			t.Fatalf("expected template evaluation error, got %v", err)
		}
	})

	t.Run("should_return_error_when_output_type_validation_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"bad": {Value: "hello", Type: "integer"},
			},
		}

		err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow)
		if err == nil || !strings.Contains(err.Error(), "outputs.bad") {
			t.Fatalf("expected type validation error, got %v", err)
		}
	})

	t.Run("should_return_error_when_output_schema_validation_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{"payload": map[string]any{"present": true}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"bad": {
					Value: "${inputs.payload}",
					Schema: map[string]any{
						"type":     "object",
						"required": []any{"missing"},
					},
				},
			},
		}

		err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow)
		if err == nil || !strings.Contains(err.Error(), "outputs.bad") {
			t.Fatalf("expected schema validation error, got %v", err)
		}
	})

	t.Run("should_return_error_when_output_cannot_be_marshaled", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{"bad": make(chan int)}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"bad": {Value: "${inputs.bad}"},
			},
		}

		err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow)
		if err == nil || !strings.Contains(err.Error(), "failed to marshal workflow outputs") {
			t.Fatalf("expected marshal error, got %v", err)
		}
	})

	t.Run("should_return_error_when_saving_outputs_artifact_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.saveArtifactFn = func(context.Context, string, corerun.Artifact, []byte) error {
			return errors.New("save failed")
		}
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"ok": {Value: "hello"},
			},
		}

		err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow)
		if err == nil || !strings.Contains(err.Error(), "failed to save workflow outputs artifact") {
			t.Fatalf("expected save error, got %v", err)
		}
	})

	t.Run("should_persist_outputs_artifact_and_emit_events_when_outputs_are_valid", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
		state := newExecutionState("run-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "outputs"}}, map[string]any{"name": "agentflow"}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
		workflow := coreworkflow.WorkflowSpec{
			Name: "outputs",
			Outputs: map[string]coreworkflow.OutputSpec{
				"message": {Value: "${inputs.name}"},
			},
		}

		if err := executor.evaluateAndPersistWorkflowOutputs(context.Background(), state, workflow); err != nil {
			t.Fatalf("expected outputs to persist, got %v", err)
		}
		if got := state.artifactCount(); got != 1 {
			t.Fatalf("expected artifact count 1, got %d", got)
		}
		if len(repo.savedArtifacts) != 1 || repo.savedArtifacts[0].art.ID != "workflow/outputs.json" {
			t.Fatalf("expected workflow outputs artifact, got %#v", repo.savedArtifacts)
		}
		if len(events.events) != 2 {
			t.Fatalf("expected artifact and output events, got %#v", events.events)
		}
		if got := string(findArtifact(t, repo, "run-1", "workflow/outputs.json")); !strings.Contains(got, "agentflow") {
			t.Fatalf("expected persisted output payload, got %s", got)
		}
	})
}

func TestShouldCloseExtensionsAndFinalizeSuccessfulRun(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	ext := &recordingExtensionRunner{}
	executor.svc.Extensions = ext
	plan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "finish-success"}}
	state := newExecutionState("run-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.set("node-1", corerun.NodeResult{RunID: "run-1", NodeID: "node-1", Status: corerun.NodeSuccess, Duration: time.Second})
	state.recordNodeMetrics(corerun.NodeResult{RunID: "run-1", NodeID: "node-1", Status: corerun.NodeSuccess, Duration: time.Second})

	result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if len(ext.closed) != 1 || ext.closed[0] != "run-1" {
		t.Fatalf("expected extension run to be closed, got %#v", ext.closed)
	}
	if len(repo.clearedCheckpoints) != 1 || repo.clearedCheckpoints[0] != "run-1" {
		t.Fatalf("expected checkpoint to be cleared on success, got %#v", repo.clearedCheckpoints)
	}
}

func TestShouldFinalizeWaitingApprovalRunsWithoutExecutingHooks(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(context.Context, coreports.ShellRequest) (coreports.ShellResult, error) {
		t.Fatal("finish should not execute hooks while waiting for approval")
		return coreports.ShellResult{}, nil
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "approval-flow"},
		Order:    []string{"node-1", "approval-1"},
	}
	state := newExecutionState("run-approval", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.cursor = 1
	state.approvalNodeID = "approval-1"
	state.approvalMessage = "Approve deployment?"

	result, err := executor.finish(context.Background(), plan, state, corerun.RunWaitingApproval, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunWaitingApproval {
		t.Fatalf("expected waiting approval status, got %s", result.Status)
	}
	if result.PauseReason != "" {
		t.Fatalf("expected no pause reason, got %q", result.PauseReason)
	}
	if result.ApprovalNodeID != "approval-1" {
		t.Fatalf("expected approval node to be preserved, got %q", result.ApprovalNodeID)
	}
	if result.ApprovalMessage != "Approve deployment?" {
		t.Fatalf("expected approval message to be preserved, got %q", result.ApprovalMessage)
	}
	if len(repo.clearedCheckpoints) != 0 {
		t.Fatalf("expected checkpoints to remain intact for waiting approval, got %#v", repo.clearedCheckpoints)
	}
	if len(events.events) == 0 {
		t.Fatal("expected waiting approval event to be emitted")
	}
	waitEvent := events.events[0]
	if waitEvent.Type != "run.wait_approval" {
		t.Fatalf("expected wait approval event, got %q", waitEvent.Type)
	}
	if got := waitEvent.Data["cursor"]; got != 1 {
		t.Fatalf("expected cursor in wait approval event, got %#v", got)
	}
	if got := waitEvent.Data["node_id"]; got != "approval-1" {
		t.Fatalf("expected node_id in wait approval event, got %#v", got)
	}
	if got := waitEvent.Data["message"]; got != "Approve deployment?" {
		t.Fatalf("expected message in wait approval event, got %#v", got)
	}
}

func TestShouldOmitApprovalMetadataWhenWaitingStateHasNoCursorOrMessage(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "approval-flow"},
		Order:    []string{"node-1"},
	}
	state := newExecutionState("run-approval-empty", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.cursor = len(plan.Order)

	result, err := executor.finish(context.Background(), plan, state, corerun.RunWaitingApproval, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunWaitingApproval {
		t.Fatalf("expected waiting approval status, got %s", result.Status)
	}
	if len(events.events) == 0 {
		t.Fatal("expected waiting approval event to be emitted")
	}
	waitEvent := events.events[0]
	if waitEvent.Type != "run.wait_approval" {
		t.Fatalf("expected wait approval event, got %q", waitEvent.Type)
	}
	if len(waitEvent.Data) != 1 || waitEvent.Data["status"] != corerun.RunWaitingApproval {
		t.Fatalf("expected only status to be emitted, got %#v", waitEvent.Data)
	}
}

func TestShouldPauseWithWorktreeMergeCauseWhenFinalizeReturnsRecoverableError(t *testing.T) {
	// The PauseReasonPauseWhenFail branch inside finish() is unreachable in the
	// current implementation: finish only assigns the local pauseReason when a
	// worktree merge is paused, while pause-when-fail is recorded earlier when
	// checkpoints are saved. There is no path that can make line 618 observe that
	// value without changing production code.
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &scriptedWorktreeProvider{
		statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: false}, nil
		},
		diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
			return coreports.ChangeSet{Empty: false, Diff: "diff --git a/file.txt b/file.txt\n", Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}}}, nil
		},
		applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
			return coreports.MergeResult{Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}}}, coreports.ErrWorktreeRecoverable
		},
	}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, map[string]coreports.WorktreeProvider{"git": provider})
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name: "wt-recoverable",
			Worktree: coreworkflow.WorktreeSpec{
				Enabled: true,
				Merge:   coreworkflow.WorktreeMergeSpec{OnConflict: "agent"},
			},
		},
	}
	state := newExecutionState("run-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.worktreeEnabled = true
	state.worktreeProvider = "git"
	state.worktree = coreports.Worktree{ID: "wt-1", Name: "wt", Path: filepath.Join(t.TempDir(), "wt"), Branch: "feature", WorkflowName: "wt-recoverable"}
	state.destinationWorkingDir = t.TempDir()
	state.set("broken", corerun.NodeResult{RunID: "run-1", NodeID: "broken", Status: corerun.NodeFailed, Error: "first failure"})

	result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunPaused {
		t.Fatalf("expected paused run, got %s", result.Status)
	}
	if result.PauseReason != corerun.PauseReasonWorktreeMerge {
		t.Fatalf("expected worktree merge pause reason, got %q", result.PauseReason)
	}
	if result.FailureReason != coreports.ErrWorktreeRecoverable.Error() {
		t.Fatalf("expected merge failure cause, got %q", result.FailureReason)
	}
	if len(repo.savedArtifacts) == 0 {
		t.Fatal("expected worktree artifacts to be persisted")
	}
	foundPauseEvent := false
	for _, event := range events.events {
		if event.Type == "run.paused" {
			foundPauseEvent = true
			if got := event.Data["reason"]; got != corerun.PauseReasonWorktreeMerge {
				t.Fatalf("expected paused event reason, got %#v", got)
			}
		}
	}
	if !foundPauseEvent {
		t.Fatal("expected paused event to be emitted")
	}
}

func TestShouldPauseWithWorktreeMergeFallbackReasonWhenMergeCompletesWithoutFailureCause(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &scriptedWorktreeProvider{
		statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: false, Commands: []coreports.GitCommand{{Command: "git status", ExitCode: 0}}}, nil
		},
		diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
			return coreports.ChangeSet{
				Empty: false,
				Diff:  "diff --git a/file.txt b/file.txt\n",
				Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
			}, nil
		},
		applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
			return coreports.MergeResult{Success: false, Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}}}, nil
		},
	}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, map[string]coreports.WorktreeProvider{"git": provider})
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name: "wt-conflict",
			Worktree: coreworkflow.WorktreeSpec{
				Enabled: true,
			},
		},
	}
	state := newExecutionState("run-2", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.worktreeEnabled = true
	state.worktreeProvider = "git"
	state.worktree = coreports.Worktree{ID: "wt-2", Name: "wt", Path: filepath.Join(t.TempDir(), "wt"), Branch: "feature", WorkflowName: "wt-conflict"}
	state.destinationWorkingDir = t.TempDir()
	state.set("broken", corerun.NodeResult{RunID: "run-2", NodeID: "broken", Status: corerun.NodeFailed, Error: "first failure"})

	result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunPaused {
		t.Fatalf("expected paused run, got %s", result.Status)
	}
	if result.PauseReason != corerun.PauseReasonWorktreeMerge {
		t.Fatalf("expected worktree merge pause reason, got %q", result.PauseReason)
	}
	if result.FailureReason != "first failure" {
		t.Fatalf("expected first failure fallback, got %q", result.FailureReason)
	}
}

func TestShouldPersistWorktreeStatusWhenRunFails(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &scriptedWorktreeProvider{
		statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{
				Clean:    false,
				Files:    []coreports.FileStatus{{Path: "file.txt", Status: "M"}},
				Commands: []coreports.GitCommand{{Command: "git status --porcelain=v1", ExitCode: 0}},
			}, nil
		},
		cleanupFn: func(context.Context, coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error) {
			return coreports.CleanupResult{Removed: true}, nil
		},
	}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, map[string]coreports.WorktreeProvider{"git": provider})
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name: "wt-failed",
			Worktree: coreworkflow.WorktreeSpec{
				Enabled: true,
				Cleanup: coreworkflow.WorktreeCleanupSpec{OnFailure: "cleanup"},
			},
		},
	}
	state := newExecutionState("run-3", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.worktreeEnabled = true
	state.worktreeProvider = "git"
	state.worktree = coreports.Worktree{ID: "wt-3", Name: "wt", Path: filepath.Join(t.TempDir(), "wt"), Branch: "feature", WorkflowName: "wt-failed"}
	state.destinationWorkingDir = t.TempDir()
	state.set("broken", corerun.NodeResult{RunID: "run-3", NodeID: "broken", Status: corerun.NodeFailed, Error: "first failure"})

	result, err := executor.finish(context.Background(), plan, state, corerun.RunFailed, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunFailed {
		t.Fatalf("expected failed run, got %s", result.Status)
	}
	if result.FailureReason != "first failure" {
		t.Fatalf("expected first failure reason, got %q", result.FailureReason)
	}
	if len(repo.savedArtifacts) == 0 {
		t.Fatal("expected worktree status artifact to be saved")
	}
	foundStatusArtifact := false
	for _, art := range repo.savedArtifacts {
		if art.art.ID == "worktree/status.json" {
			foundStatusArtifact = true
			break
		}
	}
	if !foundStatusArtifact {
		t.Fatalf("expected worktree status artifact, got %#v", repo.savedArtifacts)
	}
	if len(provider.statusReqs) != 1 {
		t.Fatalf("expected worktree status check, got %#v", provider.statusReqs)
	}
}

func TestShouldReturnFirstFailureReasonWhenRunFailsWithoutFinalError(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	plan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "failed"}}
	state := newExecutionState("run-4", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.set("broken", corerun.NodeResult{RunID: "run-4", NodeID: "broken", Status: corerun.NodeFailed, Error: "first failure"})

	result, err := executor.finish(context.Background(), plan, state, corerun.RunFailed, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunFailed {
		t.Fatalf("expected failed run, got %s", result.Status)
	}
	if result.FailureReason != "first failure" {
		t.Fatalf("expected first failure fallback, got %q", result.FailureReason)
	}
}

func TestShouldFailBeforeAndDuringHooksWhenFinishingRun(t *testing.T) {
	t.Run("should_fail_when_workflow_outputs_cannot_be_persisted", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{
				Name: "outputs-fail",
				Outputs: map[string]coreworkflow.OutputSpec{
					"bad": {Value: "${json(1)}"},
				},
			},
		}
		state := newExecutionState("run-7", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
		if err == nil || !strings.Contains(err.Error(), "outputs.bad") {
			t.Fatalf("expected outputs failure, got %v", err)
		}
		if result.Status != corerun.RunFailed {
			t.Fatalf("expected run to fail, got %s", result.Status)
		}
	})

	t.Run("should_fail_when_after_success_hook_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "echo after-success" {
				return coreports.ShellResult{ExitCode: 1}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		executor := newTestExecutor(repo, events, shell, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{
				Name:  "after-success-fail",
				Hooks: []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseAfterSuccess), Kind: "shell", Command: "echo after-success"}},
			},
		}
		state := newExecutionState("run-8", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
		if err == nil || !strings.Contains(err.Error(), "hook after_success[0] failed") {
			t.Fatalf("expected after-success hook error, got %v", err)
		}
		if result.Status != corerun.RunFailed {
			t.Fatalf("expected run to be marked failed, got %s", result.Status)
		}
	})

	t.Run("should_return_after_failure_hook_error_when_no_prior_error_exists", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "echo after-failure" {
				return coreports.ShellResult{ExitCode: 1}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		executor := newTestExecutor(repo, events, shell, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{
				Name:  "after-failure-fail",
				Hooks: []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseAfterFailure), Kind: "shell", Command: "echo after-failure"}},
			},
		}
		state := newExecutionState("run-9", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		result, err := executor.finish(context.Background(), plan, state, corerun.RunFailed, nil)
		if err == nil || !strings.Contains(err.Error(), "hook after_failure[0] failed") {
			t.Fatalf("expected after-failure hook error, got %v", err)
		}
		if result.Status != corerun.RunFailed {
			t.Fatalf("expected failed run, got %s", result.Status)
		}
	})
}

func TestShouldApplyAfterRunHookFailuresToFinalRunStatus(t *testing.T) {
	t.Run("should_mark_successful_run_failed_when_after_run_hook_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "echo after-run" {
				return coreports.ShellResult{Stderr: "hook failed", ExitCode: 1}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		executor := newTestExecutor(repo, events, shell, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{
				Name:  "after-run-success",
				Hooks: []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseAfterRun), Kind: "shell", Command: "echo after-run"}},
			},
		}
		state := newExecutionState("run-5", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		result, err := executor.finish(context.Background(), plan, state, corerun.RunSuccess, nil)
		if err == nil || !strings.Contains(err.Error(), "hook after_run[0] failed") {
			t.Fatalf("expected after-run hook error, got %v", err)
		}
		if result.Status != corerun.RunFailed {
			t.Fatalf("expected successful run to be downgraded to failed, got %s", result.Status)
		}
	})

	t.Run("should_wrap_after_failure_hook_error_when_final_error_already_exists", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "echo after-failure", "echo after-run":
				return coreports.ShellResult{ExitCode: 1}, nil
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}
		executor := newTestExecutor(repo, events, shell, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{
				Name: "after-failure",
				Hooks: []coreworkflow.HookSpec{
					{Phase: string(coreworkflow.HookPhaseAfterFailure), Kind: "shell", Command: "echo after-failure"},
					{Phase: string(coreworkflow.HookPhaseAfterRun), Kind: "shell", Command: "echo after-run"},
				},
			},
		}
		state := newExecutionState("run-6", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

		result, err := executor.finish(context.Background(), plan, state, corerun.RunFailed, errors.New("root failure"))
		if err == nil || !strings.Contains(err.Error(), "after_failure hook failed") || !strings.Contains(err.Error(), "after_run hook failed") {
			t.Fatalf("expected wrapped hook failures, got %v", err)
		}
		if result.Status != corerun.RunFailed {
			t.Fatalf("expected failed run, got %s", result.Status)
		}
	})
}
