package handlers

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestShouldManageExecutionStateMetricsAndSnapshots(t *testing.T) {
	t.Run("should_aggregate_metrics_and_return_isolated_snapshots", func(t *testing.T) {
		state := newExecutionState(
			"run-1",
			coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "workflow", Vars: map[string]any{"workflowVar": "value"}}},
			map[string]any{"input": "value"},
			map[string]any{"secret": "value"},
			corerun.NewSecretMasker(map[string]any{}),
			time.Unix(10, 0),
		)

		state.incrementAgentCalls("node-1")
		state.incrementAgentCalls("node-1")
		state.incrementBashCalls("node-1")
		state.incrementRetries()
		state.incrementRetries()
		state.recordArtifact(2)
		state.addTimeline(corerun.TimelineEntry{Timestamp: time.Unix(11, 0), Type: "node.started", NodeID: "node-1"})
		state.recordAgentUsage("anthropic", "sonnet", &coreports.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7}, 1.25)

		nodeResult := corerun.NodeResult{
			RunID:      "run-1",
			NodeID:     "node-1",
			InstanceID: "instance-1",
			Status:     corerun.NodeFailed,
			Path:       []string{"root", "node-1"},
			Duration:   1500 * time.Millisecond,
			Attempts:   2,
			Stdout:     "abc",
			Stderr:     "xy",
			Error:      "node failed",
			Artifacts: []corerun.ArtifactRef{
				{ID: "artifact-1", Name: "Report File.pdf", MediaType: "application/pdf"},
			},
		}
		state.recordNodeMetrics(nodeResult)
		state.recordNodeMetrics(corerun.NodeResult{
			RunID:      "run-1",
			NodeID:     "node-1",
			InstanceID: "instance-1",
			Status:     corerun.NodeFailed,
			Duration:   500 * time.Millisecond,
			Attempts:   1,
			Stdout:     "d",
		})

		metrics := state.nodeMetricsMap()["node-1"]
		if metrics.AgentCalls != 2 {
			t.Fatalf("expected agent calls to be retained, got %#v", metrics)
		}
		if metrics.BashCalls != 1 {
			t.Fatalf("expected bash calls to be retained, got %#v", metrics)
		}
		if metrics.DurationMS != 2000 {
			t.Fatalf("expected aggregated duration, got %#v", metrics)
		}
		if metrics.Attempts != 3 || metrics.Retries != 1 {
			t.Fatalf("expected aggregated attempts/retries, got %#v", metrics)
		}
		if metrics.StdoutBytes != 4 || metrics.StderrBytes != 2 {
			t.Fatalf("expected aggregated output sizes, got %#v", metrics)
		}
		if metrics.ArtifactCount != 1 || metrics.FirstError != "node failed" {
			t.Fatalf("expected merged node metrics, got %#v", metrics)
		}

		originalNodes := state.nodeMetricsMap()
		nodesCopy := state.nodeMetricsMap()
		nodesCopy["node-1"] = corerun.NodeMetrics{}
		if state.nodeMetricsMap()["node-1"].NodeID != "node-1" {
			t.Fatal("expected node metrics map to be copied on read")
		}

		usageCopy := state.agentUsage()
		usageCopy[0].Provider = "changed"
		if state.agentUsage()[0].Provider != "anthropic" {
			t.Fatal("expected agent usage slice to be copied on read")
		}

		timelineCopy := state.timeline()
		timelineCopy[0].Type = "changed"
		if state.timeline()[0].Type != "node.started" {
			t.Fatal("expected timeline slice to be copied on read")
		}

		state.recordFirstError("")
		state.recordFirstError("first failure")
		state.recordFirstError("second failure")
		if got := state.firstError(); got != "first failure" {
			t.Fatalf("expected first error to remain stable, got %q", got)
		}

		state.restoreMetrics(corerun.CheckpointMetrics{
			AgentCalls:    9,
			BashCalls:     8,
			Retries:       7,
			ArtifactCount: 6,
			FirstError:    "restored failure",
		})
		if got := state.agentCalls(); got != 9 {
			t.Fatalf("expected restored agent calls, got %d", got)
		}
		if got := state.bashCalls(); got != 8 {
			t.Fatalf("expected restored bash calls, got %d", got)
		}
		if got := state.retries(); got != 7 {
			t.Fatalf("expected restored retries, got %d", got)
		}
		if got := state.artifactCount(); got != 6 {
			t.Fatalf("expected restored artifact count, got %d", got)
		}
		if got := state.firstError(); got != "restored failure" {
			t.Fatalf("expected restored first error, got %q", got)
		}
		if !reflect.DeepEqual(state.nodeMetricsMap(), originalNodes) {
			t.Fatalf("expected nil restore fields to preserve node metrics, got %#v", state.nodeMetricsMap())
		}
		if len(state.agentUsage()) != 1 || len(state.timeline()) != 1 {
			t.Fatalf("expected nil restore fields to preserve slices, got usage=%#v timeline=%#v", state.agentUsage(), state.timeline())
		}
	})

	t.Run("should_resolve_context_dependencies_and_fail_fast", func(t *testing.T) {
		root := newExecutionState(
			"run-2",
			coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "root", Execution: coreworkflow.ExecutionSpec{FailFast: ptrBool(false)}}},
			map[string]any{"input": "value"},
			map[string]any{"secret": "value"},
			corerun.NewSecretMasker(map[string]any{}),
			time.Unix(20, 0),
		)
		root.nodes["root-node"] = map[string]any{"status": "root"}
		root.results["root-result"] = corerun.NodeResult{NodeID: "root-result", Status: corerun.NodeSuccess}

		child := root.spawn(
			coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "child", Vars: map[string]any{"workflowVar": "value"}}},
			[]string{"child", "path"},
		)
		child.item = map[string]any{"name": "child"}
		child.index = ptrInt(3)
		child.total = ptrInt(5)
		child.nodes["child-node"] = map[string]any{"status": "child"}
		child.results["child-result"] = corerun.NodeResult{NodeID: "child-result", Status: corerun.NodeSuccess}

		if !child.hasResult("root-result") {
			t.Fatal("expected child state to resolve parent results")
		}
		if child.hasResult("missing") {
			t.Fatal("expected missing result lookup to return false")
		}
		if err := child.dependenciesReady(coreworkflow.NodeSpec{DependsOn: []string{"root-result", "child-result"}}); err != nil {
			t.Fatalf("expected dependencies to be ready, got %v", err)
		}
		if err := child.dependenciesReady(coreworkflow.NodeSpec{DependsOn: []string{"missing"}}); err == nil || !strings.Contains(err.Error(), "dependency \"missing\" has not completed") {
			t.Fatalf("expected dependency error, got %v", err)
		}

		contextValue := child.evalContext(nil, nil, nil)
		if got := contextValue.Run["id"]; got != "run-2" {
			t.Fatalf("expected run id in eval context, got %#v", got)
		}
		if got := contextValue.Run["workflow"]; got != "child" {
			t.Fatalf("expected workflow name in eval context, got %#v", got)
		}
		if got := contextValue.Index; got == nil || *got != 3 {
			t.Fatalf("expected child index in eval context, got %#v", got)
		}
		if got := contextValue.Total; got == nil || *got != 5 {
			t.Fatalf("expected child total in eval context, got %#v", got)
		}
		if got := contextValue.Item; got == nil || got.(map[string]any)["name"] != "child" {
			t.Fatalf("expected child item in eval context, got %#v", got)
		}
		if got := contextValue.Nodes["root-node"].(map[string]any)["status"]; got != "root" {
			t.Fatalf("expected merged parent nodes in eval context, got %#v", got)
		}

		overridden := child.evalContext(ptrInt(9), ptrInt(11), "override")
		if got := overridden.Index; got == nil || *got != 9 {
			t.Fatalf("expected explicit index override, got %#v", got)
		}
		if got := overridden.Total; got == nil || *got != 11 {
			t.Fatalf("expected explicit total override, got %#v", got)
		}
		if got := overridden.Item; got != "override" {
			t.Fatalf("expected explicit item override, got %#v", got)
		}

		if got := child.failFast(coreworkflow.NodeSpec{FailFast: ptrBool(true)}); !got {
			t.Fatal("expected node fail-fast override to win")
		}
		child.plan.Workflow.Execution.FailFast = ptrBool(false)
		if got := child.failFast(coreworkflow.NodeSpec{}); got {
			t.Fatal("expected workflow fail-fast override to be respected")
		}

		child.path = []string{"child", "node"}
		child.set("node-default-path", corerun.NodeResult{
			RunID:     "run-2",
			NodeID:    "node-default-path",
			Status:    corerun.NodeSuccess,
			Artifacts: []corerun.ArtifactRef{{ID: "artifact-2", Name: "Report File.pdf", MediaType: "application/pdf"}},
		})
		if got := child.results["node-default-path"].Path; !reflect.DeepEqual(got, []string{"child", "node"}) {
			t.Fatalf("expected default path to be copied from state, got %#v", got)
		}
		artifacts := child.nodes["node-default-path"].(map[string]any)["artifacts"].(map[string]any)
		if _, ok := artifacts["report_file_pdf"]; !ok {
			t.Fatalf("expected artifact key to be normalized, got %#v", artifacts)
		}

		explicitPath := []string{"explicit", "path"}
		child.set("node-explicit-path", corerun.NodeResult{
			RunID:  "run-2",
			NodeID: "node-explicit-path",
			Status: corerun.NodeSuccess,
			Path:   explicitPath,
		})
		if got := child.results["node-explicit-path"].Path; !reflect.DeepEqual(got, explicitPath) {
			t.Fatalf("expected explicit path to be preserved, got %#v", got)
		}

		child.incrementRetries()
		if got := root.retries(); got != 1 {
			t.Fatalf("expected spawned state to share metrics, got %d", got)
		}
	})
}

func TestShouldPersistAndSkipCheckpointsFromExecutionState(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	root := newExecutionState(
		"run-3",
		coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "workflow"}},
		map[string]any{"input": "value"},
		map[string]any{},
		corerun.NewSecretMasker(map[string]any{}),
		executor.now(),
	)

	if err := executor.saveCheckpoint(context.Background(), root, true, 4, "retry-node", corerun.PauseReasonManual); err != nil {
		t.Fatalf("save checkpoint failed: %v", err)
	}
	if len(repo.savedCheckpoints) != 1 {
		t.Fatalf("expected checkpoint to be saved, got %#v", repo.savedCheckpoints)
	}
	checkpoint := repo.savedCheckpoints[0]
	if checkpoint.Status != corerun.RunPaused || checkpoint.Reason != corerun.PauseReasonManual {
		t.Fatalf("expected paused checkpoint with manual reason, got %#v", checkpoint)
	}
	if checkpoint.Cursor != 4 || checkpoint.RetryNodeID != "retry-node" {
		t.Fatalf("expected checkpoint metadata to be preserved, got %#v", checkpoint)
	}

	if err := executor.saveApprovalCheckpoint(context.Background(), root, 9, corerun.ApprovalCheckpoint{NodeID: "gate", Message: "Approve?"}); err != nil {
		t.Fatalf("save approval checkpoint failed: %v", err)
	}
	if len(repo.savedCheckpoints) != 2 {
		t.Fatalf("expected approval checkpoint to be saved, got %#v", repo.savedCheckpoints)
	}
	approvalCheckpoint := repo.savedCheckpoints[1]
	if approvalCheckpoint.Status != corerun.RunWaitingApproval || approvalCheckpoint.Approval == nil {
		t.Fatalf("expected waiting approval checkpoint, got %#v", approvalCheckpoint)
	}
	if approvalCheckpoint.Approval.NodeID != "gate" || approvalCheckpoint.Approval.Message != "Approve?" {
		t.Fatalf("expected approval metadata to be preserved, got %#v", approvalCheckpoint.Approval)
	}

	child := root.spawn(coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "child"}}, []string{"child"})
	if err := executor.saveCheckpoint(context.Background(), nil, true, 0, "", corerun.PauseReasonManual); err != nil {
		t.Fatalf("nil checkpoint save should be ignored, got %v", err)
	}
	if err := executor.saveCheckpoint(context.Background(), child, true, 0, "", corerun.PauseReasonManual); err != nil {
		t.Fatalf("nested checkpoint save should be ignored, got %v", err)
	}
	if err := executor.saveCheckpoint(context.Background(), root, false, 0, "", corerun.PauseReasonManual); err != nil {
		t.Fatalf("disabled checkpoint save should be ignored, got %v", err)
	}
	if err := executor.saveApprovalCheckpoint(context.Background(), nil, 0, corerun.ApprovalCheckpoint{NodeID: "gate"}); err != nil {
		t.Fatalf("nil approval checkpoint save should be ignored, got %v", err)
	}
	if err := executor.saveApprovalCheckpoint(context.Background(), child, 0, corerun.ApprovalCheckpoint{NodeID: "gate"}); err != nil {
		t.Fatalf("nested approval checkpoint save should be ignored, got %v", err)
	}
	if len(repo.savedCheckpoints) != 2 {
		t.Fatalf("expected guard clauses to skip additional checkpoint writes, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldFinalizeCancelledRuns(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(context.Context, coreports.ShellRequest) (coreports.ShellResult, error) {
		return coreports.ShellResult{ExitCode: 0}, nil
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name:  "cancelled-run",
			Hooks: []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseAfterRun), Kind: "shell", Command: "echo after-run"}},
		},
	}
	state := newExecutionState("run-4", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())

	result, err := executor.finish(context.Background(), plan, state, corerun.RunCancelled, nil)
	if err != nil {
		t.Fatalf("finish failed: %v", err)
	}
	if result.Status != corerun.RunCancelled {
		t.Fatalf("expected cancelled result, got %s", result.Status)
	}
	if result.FailureReason != "" {
		t.Fatalf("expected no failure reason for cancelled runs, got %q", result.FailureReason)
	}
	if len(shell.calls) != 1 || shell.calls[0].Command != "echo after-run" {
		t.Fatalf("expected after-run hook to execute, got %#v", shell.calls)
	}
	if len(repo.clearedCheckpoints) != 1 || repo.clearedCheckpoints[0] != "run-4" {
		t.Fatalf("expected cancelled runs to clear checkpoints, got %#v", repo.clearedCheckpoints)
	}
	foundCancelledEvent := false
	for _, event := range events.events {
		if event.Type == "run.failed" {
			foundCancelledEvent = true
			break
		}
	}
	if !foundCancelledEvent {
		t.Fatalf("expected cancelled run to emit a failed terminal event, got %#v", events.events)
	}
	if len(repo.finalizedSummaries) != 1 || repo.finalizedSummaries[0].Status != corerun.RunCancelled {
		t.Fatalf("expected cancelled summary to be finalized, got %#v", repo.finalizedSummaries)
	}
	if result.Summary.Status != corerun.RunCancelled {
		t.Fatalf("expected summary to reflect cancelled status, got %#v", result.Summary)
	}
	if result.Summary.Workflow != "cancelled-run" {
		t.Fatalf("expected summary workflow to be preserved, got %#v", result.Summary)
	}
}

func ptrInt(v int) *int { return &v }
