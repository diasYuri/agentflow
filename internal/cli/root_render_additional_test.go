package cli

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/spf13/cobra"
)

func TestRenderWorkflowArtifactsAndArtifactBranches(t *testing.T) {
	t.Run("artifacts", func(t *testing.T) {
		var out bytes.Buffer
		if err := renderWorkflowArtifacts(&out, daemon.WorkflowArtifactsResponse{}, string(workflowOutputText)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), "No artifacts") {
			t.Fatalf("expected empty-state message, got %q", out.String())
		}

		out.Reset()
		if err := renderWorkflowArtifacts(&out, daemon.WorkflowArtifactsResponse{
			Artifacts: []daemon.WorkflowArtifactDTO{
				{ID: "tiny", Name: "tiny", MediaType: "text/plain", SizeBytes: 500},
				{ID: "kib", Name: "kib", MediaType: "application/json", SizeBytes: 2048, NodeID: "node-1", InstanceID: "inst-1"},
				{ID: "mib", Name: "mib", MediaType: "application/octet-stream", SizeBytes: 2 * 1024 * 1024},
			},
		}, string(workflowOutputText)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := out.String()
		for _, want := range []string{"ID", "tiny", "500 B", "2.0 KiB", "2.0 MiB", "node-1", "inst-1", "-"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		if err := renderWorkflowArtifacts(&out, daemon.WorkflowArtifactsResponse{
			RunID: "run-1",
			Artifacts: []daemon.WorkflowArtifactDTO{
				{ID: "tiny", Name: "tiny", MediaType: "text/plain", SizeBytes: 500},
			},
		}, string(workflowOutputJSON)); err != nil {
			t.Fatalf("unexpected json error: %v", err)
		}
		if !strings.Contains(out.String(), `"id":"tiny"`) {
			t.Fatalf("expected json output, got %q", out.String())
		}

		err := renderWorkflowArtifacts(bytes.NewBuffer(nil), daemon.WorkflowArtifactsResponse{
			Artifacts: []daemon.WorkflowArtifactDTO{{
				ID:        "bad",
				Name:      "bad",
				CreatedAt: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
			}},
		}, string(workflowOutputJSON))
		if err == nil {
			t.Fatal("expected json marshal error for out-of-range time")
		}
	})

	t.Run("artifact", func(t *testing.T) {
		var out bytes.Buffer
		if err := renderWorkflowArtifact(&out, daemon.WorkflowArtifactResponse{
			ID:           "artifact-1",
			Name:         "artifact-1",
			SizeBytes:    12,
			MediaType:    "text/plain",
			Kind:         "output",
			NodeID:       "node-1",
			InstanceID:   "inst-1",
			Description:  "plain text artifact",
			Truncated:    true,
			IsText:       true,
			TextContent:  "hello world",
			CreatedAt:    time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
			RelativePath: "artifacts/artifact-1.txt",
		}, string(workflowOutputText)); err != nil {
			t.Fatalf("unexpected text render error: %v", err)
		}
		got := out.String()
		for _, want := range []string{"id: artifact-1", "node_id: node-1", "instance_id: inst-1", "description: plain text artifact", "truncated: true", "Content", "hello world"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		if err := renderWorkflowArtifact(&out, daemon.WorkflowArtifactResponse{
			ID:          "artifact-2",
			Name:        "artifact-2",
			SizeBytes:   32,
			MediaType:   "application/octet-stream",
			Kind:        "input",
			Encoding:    "base64",
			Content:     "ZGF0YQ==",
			Description: "binary payload",
		}, string(workflowOutputText)); err != nil {
			t.Fatalf("unexpected binary render error: %v", err)
		}
		if !strings.Contains(out.String(), "[binary content, base64 encoded") {
			t.Fatalf("expected binary content note, got %q", out.String())
		}

		out.Reset()
		if err := renderWorkflowArtifact(&out, daemon.WorkflowArtifactResponse{
			ID:        "artifact-3",
			Name:      "artifact-3",
			SizeBytes: 64,
			MediaType: "application/octet-stream",
			Kind:      "input",
		}, string(workflowOutputText)); err != nil {
			t.Fatalf("unexpected omitted-binary render error: %v", err)
		}
		if !strings.Contains(out.String(), "[binary content omitted, size") {
			t.Fatalf("expected omitted binary note, got %q", out.String())
		}

		out.Reset()
		if err := renderWorkflowArtifact(&out, daemon.WorkflowArtifactResponse{
			ID:        "artifact-4",
			Name:      "artifact-4",
			SizeBytes: 12,
			MediaType: "text/plain",
			Kind:      "output",
		}, string(workflowOutputJSON)); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"id":"artifact-4"`) {
			t.Fatalf("expected json output, got %q", out.String())
		}

		err := renderWorkflowArtifact(bytes.NewBuffer(nil), daemon.WorkflowArtifactResponse{
			ID:        "artifact-5",
			Name:      "artifact-5",
			SizeBytes: 12,
			MediaType: "text/plain",
			Kind:      "output",
			CreatedAt: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
		}, string(workflowOutputJSON))
		if err == nil {
			t.Fatal("expected json marshal error for artifact response")
		}
	})
}

func TestRenderWorkflowStatusSummaryTimelineInspectAndListBranches(t *testing.T) {
	started := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	finished := started.Add(2 * time.Minute)
	approvalAt := started.Add(3 * time.Minute)
	run := daemon.WorkflowRun{
		ID:              "run-1",
		Workflow:        "demo",
		Status:          "paused",
		RunDir:          "/tmp/run-1",
		StartedAt:       started,
		FinishedAt:      finished,
		CurrentStep:     "plan",
		CompletedSteps:  []string{"setup"},
		PendingSteps:    []string{"ship"},
		TotalSteps:      2,
		PauseReason:     "waiting for input",
		ApprovalNodeID:  "approve-node",
		ApprovalMessage: "approve the run",
		ApprovalAt:      approvalAt,
		ResumeCount:     2,
		Error:           "boom",
		TerminalError:   "terminal boom",
		FailureReason:   "failed node",
		Tag:             "release",
		PausedAt:        started.Add(30 * time.Second),
	}

	t.Run("status", func(t *testing.T) {
		var out bytes.Buffer
		if err := renderWorkflowStatus(&out, run, string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := out.String()
		for _, want := range []string{
			"Workflow status",
			"id: run-1",
			"tag: release",
			"pause_reason: waiting for input",
			"resume_count: 2",
			"approval_node: approve-node",
			"approval_message: approve the run",
			"approval_at:",
			"terminal_error: terminal boom",
			"hint: run `agentflow workflow resume run-1` to continue",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		waitApproval := run
		waitApproval.Status = "wait_approval"
		if err := renderWorkflowStatus(&out, waitApproval, string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected wait-approval render error: %v", err)
		}
		if !strings.Contains(out.String(), "approve run-1") || !strings.Contains(out.String(), "reject run-1") {
			t.Fatalf("expected approval hint, got %q", out.String())
		}

		out.Reset()
		if err := renderWorkflowStatus(&out, run, string(workflowOutputJSON), true); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"id":"run-1"`) {
			t.Fatalf("expected json output, got %q", out.String())
		}

		err := renderWorkflowStatus(bytes.NewBuffer(nil), daemon.WorkflowRun{
			ID:         "run-2",
			Workflow:   "demo",
			Status:     "running",
			StartedAt:  time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
			FinishedAt: finished,
		}, string(workflowOutputJSON), true)
		if err == nil {
			t.Fatal("expected json marshal error for workflow status")
		}
	})

	t.Run("summary", func(t *testing.T) {
		resp := daemon.WorkflowSummaryResponse{
			RunID: "run-1",
			Summary: corerun.Summary{
				RunID:         "run-1",
				Workflow:      "demo",
				Status:        "success",
				StartedAt:     started,
				FinishedAt:    finished,
				DurationMS:    120000,
				AgentCalls:    4,
				BashCalls:     7,
				FailedNodes:   1,
				Retries:       2,
				ArtifactCount: 3,
				Tag:           "release",
				FirstError:    "node failed",
				SlowestNodes:  []corerun.SlowestNode{{NodeID: "slow-1", DurationMS: 1000}},
				AgentUsage: []corerun.AgentUsage{{
					Provider:     "codex",
					InputTokens:  10,
					OutputTokens: 20,
					CostUSD:      1.5,
				}},
			},
		}

		var out bytes.Buffer
		if err := renderWorkflowSummary(&out, resp, string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := out.String()
		for _, want := range []string{
			"Workflow summary",
			"run_id: run-1",
			"duration: 2m0s",
			"tag: release",
			"first_error: node failed",
			"Slowest nodes",
			"slow-1: 1s",
			"Agent usage",
			"codex: tokens=10/20 cost=1.5000",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		if err := renderWorkflowSummary(&out, resp, string(workflowOutputJSON), true); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"agent_calls":4`) {
			t.Fatalf("expected json summary output, got %q", out.String())
		}

		resp.Summary.AgentUsage = []corerun.AgentUsage{{Provider: "codex", CostUSD: math.NaN()}}
		if err := renderWorkflowSummary(bytes.NewBuffer(nil), resp, string(workflowOutputJSON), true); err == nil {
			t.Fatal("expected json marshal error for summary response")
		}
	})

	t.Run("timeline", func(t *testing.T) {
		resp := daemon.WorkflowTimelineResponse{
			RunID: "run-1",
			Entries: []corerun.TimelineEntry{
				{Timestamp: started, Type: "run.started"},
				{Timestamp: finished, Type: "node.completed", NodeID: "node-1", InstanceID: "inst-1", Attempt: 2, DurationMS: 1500},
			},
			NextCursor: 7,
			HasMore:    true,
		}

		var out bytes.Buffer
		if err := renderWorkflowTimeline(&out, resp, string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := out.String()
		for _, want := range []string{"Workflow timeline", "run_id: run-1", "node.completed [node-1/inst-1 attempt=2] (1.5s)", "--more (cursor=7)"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		if err := renderWorkflowTimeline(&out, resp, string(workflowOutputJSON), true); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"next_cursor":7`) {
			t.Fatalf("expected json timeline output, got %q", out.String())
		}

		err := renderWorkflowTimeline(bytes.NewBuffer(nil), daemon.WorkflowTimelineResponse{
			RunID: "run-1",
			Entries: []corerun.TimelineEntry{{
				Timestamp: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
				Type:      "run.started",
			}},
		}, string(workflowOutputJSON), true)
		if err == nil {
			t.Fatal("expected json marshal error for timeline response")
		}
	})

	t.Run("inspect", func(t *testing.T) {
		resp := daemon.WorkflowInspectResponse{
			RunID:           "run-1",
			Workflow:        "demo",
			Status:          "failed",
			StartedAt:       started,
			FinishedAt:      finished,
			DurationMS:      120000,
			CurrentStep:     "ship",
			CompletedSteps:  []string{"setup"},
			PendingSteps:    []string{"review"},
			TotalSteps:      2,
			FailedNodes:     1,
			Retries:         2,
			AgentCalls:      4,
			BashCalls:       7,
			NodeCount:       9,
			ArtifactCount:   3,
			Tag:             "release",
			ApprovalNodeID:  "approve-node",
			ApprovalMessage: "approve the run",
			ApprovalAt:      approvalAt,
			FirstError:      "node failed",
			Error:           "boom",
			FailureReason:   "failed node",
			SlowestNodes:    []corerun.SlowestNode{{NodeID: "slow-1", DurationMS: 1000}},
		}

		var out bytes.Buffer
		if err := renderWorkflowInspect(&out, resp, string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := out.String()
		for _, want := range []string{
			"Workflow inspect",
			"run_id: run-1",
			"tag: release",
			"approval_node: approve-node",
			"approval_message: approve the run",
			"first_error: node failed",
			"error: boom",
			"failure_reason: failed node",
			"Slowest nodes",
			"slow-1: 1s",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}

		out.Reset()
		if err := renderWorkflowInspect(&out, resp, string(workflowOutputJSON), true); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"node_count":9`) {
			t.Fatalf("expected json inspect output, got %q", out.String())
		}

		err := renderWorkflowInspect(bytes.NewBuffer(nil), daemon.WorkflowInspectResponse{
			RunID:     "run-1",
			Workflow:  "demo",
			Status:    "running",
			StartedAt: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
		}, string(workflowOutputJSON), true)
		if err == nil {
			t.Fatal("expected json marshal error for inspect response")
		}
	})

	t.Run("list", func(t *testing.T) {
		run := daemon.WorkflowRun{
			ID:        "run-1",
			Workflow:  "demo",
			Status:    "running",
			RunDir:    "/tmp/run-1",
			StartedAt: started,
		}

		var out bytes.Buffer
		if err := renderWorkflowList(&out, []daemon.WorkflowRun{run}, string(workflowOutputJSON), true, false); err != nil {
			t.Fatalf("unexpected json render error: %v", err)
		}
		if !strings.Contains(out.String(), `"id":"run-1"`) {
			t.Fatalf("expected json list output, got %q", out.String())
		}

		err := renderWorkflowList(bytes.NewBuffer(nil), []daemon.WorkflowRun{{
			ID:        "run-2",
			Workflow:  "demo",
			Status:    "running",
			RunDir:    "/tmp/run-2",
			StartedAt: time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC),
		}}, string(workflowOutputJSON), true, false)
		if err == nil {
			t.Fatal("expected json marshal error for list response")
		}
	})
}

func TestPrintRunAndDryRunResultCoverBranches(t *testing.T) {
	var out bytes.Buffer
	printRun(newTestCommand(&out), daemon.WorkflowRun{
		ID:              "run-1",
		RunDir:          "/tmp/run-1",
		Status:          "failed",
		Tag:             "release",
		CurrentStep:     "ship",
		PauseReason:     "paused by user",
		ApprovalNodeID:  "approve-node",
		ApprovalMessage: "approve the run",
		ApprovalAt:      time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		ResumeCount:     3,
		Error:           "boom",
		FailureReason:   "failed node",
		TerminalError:   "terminal boom",
	}, false)
	got := out.String()
	for _, want := range []string{
		"Run",
		"run_id: run-1",
		"tag: release",
		"step: ship",
		"pause_reason: paused by user",
		"approval_node: approve-node",
		"approval_message: approve the run",
		"approval_at:",
		"resume_count: 3",
		"error: boom",
		"failure_reason: failed node",
		"terminal_error: terminal boom",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in output:\n%s", want, got)
		}
	}

	out.Reset()
	plan := workflow.ExecutionPlan{
		Workflow: workflow.WorkflowSpec{Name: "demo"},
		Order:    []string{"plan", "ship"},
		Nodes:    map[string]workflow.PlannedNode{"plan": {Index: 0}},
	}
	resolved := map[string]any{"value": "ok"}
	if err := printDryRunResult(&out, plan, resolved); err != nil {
		t.Fatalf("unexpected dry-run error: %v", err)
	}
	if !strings.Contains(out.String(), `"workflow": "demo"`) || !strings.Contains(out.String(), `"order": [`) {
		t.Fatalf("expected dry-run json output, got %q", out.String())
	}

	if err := printDryRunResult(bytes.NewBuffer(nil), plan, map[string]any{"bad": math.NaN()}); err == nil {
		t.Fatal("expected dry-run json marshal error")
	}
}

func newTestCommand(out *bytes.Buffer) *cobra.Command {
	cmd := &cobra.Command{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	return cmd
}
