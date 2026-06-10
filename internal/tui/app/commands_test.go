package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/diasYuri/agentflow/internal/tui/client"
)

func TestShouldBuildCommandMessagesWhenExecutingCommandBuilders(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should_return_daemon_status_msg_when_refreshing_daemon_status",
			run: func(t *testing.T) {
				t.Helper()

				wantState := client.DaemonState{Status: client.DaemonAvailable, Running: true}
				fake := &client.FakeClient{
					DaemonStateFunc: func(ctx context.Context) (client.DaemonState, error) {
						return wantState, nil
					},
				}

				got := refreshDaemonStatusCmd(fake)()
				if !reflect.DeepEqual(got, DaemonStatusMsg{State: wantState}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_runs_list_msg_when_fetching_runs",
			run: func(t *testing.T) {
				t.Helper()

				wantRuns := []client.RunSummary{{ID: "r1"}}
				fake := &client.FakeClient{
					ListRunsFunc: func(ctx context.Context) ([]client.RunSummary, error) {
						return wantRuns, nil
					},
				}

				got := fetchRunsCmd(fake)()
				if !reflect.DeepEqual(got, RunsListMsg{Runs: wantRuns}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_detail_msg_when_fetching_run_detail",
			run: func(t *testing.T) {
				t.Helper()

				wantRun := client.RunSummary{ID: "r1", Status: "running"}
				var gotRunID string
				fake := &client.FakeClient{
					GetRunFunc: func(ctx context.Context, runID string) (client.RunSummary, error) {
						gotRunID = runID
						return wantRun, nil
					},
				}

				got := fetchRunDetailCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, RunDetailMsg{RunID: "r1", Run: wantRun}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_logs_msg_when_fetching_run_logs",
			run: func(t *testing.T) {
				t.Helper()

				wantLines := []string{"line 1", "line 2"}
				var gotRunID string
				fake := &client.FakeClient{
					GetRunLogsFunc: func(ctx context.Context, runID string) ([]string, error) {
						gotRunID = runID
						return wantLines, nil
					},
				}

				got := fetchRunLogsCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, RunLogsMsg{RunID: "r1", Lines: wantLines}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_events_msg_when_fetching_run_events",
			run: func(t *testing.T) {
				t.Helper()

				wantBatch := client.EventBatch{
					Events:     []client.EventLine{{Cursor: 1, Type: "start"}},
					NextCursor: 99,
					HasMore:    true,
				}
				var gotRunID string
				var gotCursor int
				var gotLimit int
				fake := &client.FakeClient{
					GetRunEventsFunc: func(ctx context.Context, runID string, cursor, limit int) (client.EventBatch, error) {
						gotRunID = runID
						gotCursor = cursor
						gotLimit = limit
						return wantBatch, nil
					},
				}

				got := fetchRunEventsCmd(fake, "r1", 7)()
				if gotRunID != "r1" || gotCursor != 7 || gotLimit != 100 {
					t.Fatalf("unexpected arguments: runID=%s cursor=%d limit=%d", gotRunID, gotCursor, gotLimit)
				}
				if !reflect.DeepEqual(got, RunEventsMsg{RunID: "r1", Batch: wantBatch}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_artifact_msg_when_fetching_artifact",
			run: func(t *testing.T) {
				t.Helper()

				wantArtifact := client.ArtifactSummary{ID: "a1", Name: "file.txt"}
				var gotRunID string
				var gotArtifactID string
				fake := &client.FakeClient{
					GetArtifactFunc: func(ctx context.Context, runID, artifactID string) (client.ArtifactSummary, error) {
						gotRunID = runID
						gotArtifactID = artifactID
						return wantArtifact, nil
					},
				}

				got := fetchArtifactCmd(fake, "r1", "a1")()
				if gotRunID != "r1" || gotArtifactID != "a1" {
					t.Fatalf("unexpected arguments: runID=%s artifactID=%s", gotRunID, gotArtifactID)
				}
				if !reflect.DeepEqual(got, ArtifactMsg{RunID: "r1", Artifact: wantArtifact}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_artifacts_msg_when_listing_artifacts",
			run: func(t *testing.T) {
				t.Helper()

				wantArtifacts := []client.ArtifactSummary{{ID: "a1"}}
				var gotRunID string
				fake := &client.FakeClient{
					ListArtifactsFunc: func(ctx context.Context, runID string) ([]client.ArtifactSummary, error) {
						gotRunID = runID
						return wantArtifacts, nil
					},
				}

				got := fetchRunArtifactsCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, RunArtifactsMsg{RunID: "r1", Artifacts: wantArtifacts}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_nodes_msg_when_fetching_nodes",
			run: func(t *testing.T) {
				t.Helper()

				wantNodes := []client.NodeSummary{{NodeID: "n1"}}
				var gotRunID string
				fake := &client.FakeClient{
					GetRunNodesFunc: func(ctx context.Context, runID string) ([]client.NodeSummary, error) {
						gotRunID = runID
						return wantNodes, nil
					},
				}

				got := fetchRunNodesCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, RunNodesMsg{RunID: "r1", Nodes: wantNodes}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_run_plan_msg_when_fetching_plan",
			run: func(t *testing.T) {
				t.Helper()

				wantPlan := client.PlanSummary{}
				var gotRunID string
				fake := &client.FakeClient{
					GetRunPlanFunc: func(ctx context.Context, runID string) (client.PlanSummary, error) {
						gotRunID = runID
						return wantPlan, nil
					},
				}

				got := fetchRunPlanCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, RunPlanMsg{RunID: "r1", Plan: wantPlan}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_control_msg_when_cancelling_run",
			run: func(t *testing.T) {
				t.Helper()

				var gotRunID string
				fake := &client.FakeClient{
					CancelRunFunc: func(ctx context.Context, runID string) error {
						gotRunID = runID
						return nil
					},
				}

				got := cancelRunCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, ControlMsg{RunID: "r1", Action: "cancel"}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_control_msg_when_pausing_run",
			run: func(t *testing.T) {
				t.Helper()

				var gotRunID string
				fake := &client.FakeClient{
					PauseRunFunc: func(ctx context.Context, runID string) error {
						gotRunID = runID
						return nil
					},
				}

				got := pauseRunCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, ControlMsg{RunID: "r1", Action: "pause"}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_control_msg_when_resuming_run",
			run: func(t *testing.T) {
				t.Helper()

				var gotRunID string
				fake := &client.FakeClient{
					ResumeRunFunc: func(ctx context.Context, runID string) error {
						gotRunID = runID
						return nil
					},
				}

				got := resumeRunCmd(fake, "r1")()
				if gotRunID != "r1" {
					t.Fatalf("expected runID r1, got %s", gotRunID)
				}
				if !reflect.DeepEqual(got, ControlMsg{RunID: "r1", Action: "resume"}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_workflows_list_msg_when_listing_workflows",
			run: func(t *testing.T) {
				t.Helper()

				wantWorkflows := []client.LocalWorkflow{{Name: "wf", Path: "/tmp/wf.yaml"}}
				var gotCalled bool
				fake := &client.FakeClient{
					ListLocalWorkflowsFunc: func(ctx context.Context) ([]client.LocalWorkflow, error) {
						gotCalled = true
						return wantWorkflows, nil
					},
				}

				got := listWorkflowsCmd(fake)()
				if !gotCalled {
					t.Fatal("expected list workflows client method to be called")
				}
				if !reflect.DeepEqual(got, WorkflowsListMsg{Workflows: wantWorkflows}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_validation_msg_when_validating_workflow",
			run: func(t *testing.T) {
				t.Helper()

				var gotRef string
				fake := &client.FakeClient{
					ValidateWorkflowFunc: func(ctx context.Context, ref string) error {
						gotRef = ref
						return nil
					},
				}

				got := validateWorkflowCmd(fake, "/tmp/wf.yaml")()
				if gotRef != "/tmp/wf.yaml" {
					t.Fatalf("expected workflow ref /tmp/wf.yaml, got %s", gotRef)
				}
				if !reflect.DeepEqual(got, WorkflowValidateMsg{Ref: "/tmp/wf.yaml"}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_graph_msg_when_generating_workflow_graph",
			run: func(t *testing.T) {
				t.Helper()

				var gotRef string
				fake := &client.FakeClient{
					GraphWorkflowFunc: func(ctx context.Context, ref string) (string, error) {
						gotRef = ref
						return "graph TD\nA-->B", nil
					},
				}

				got := graphWorkflowCmd(fake, "/tmp/wf.yaml")()
				if gotRef != "/tmp/wf.yaml" {
					t.Fatalf("expected workflow ref /tmp/wf.yaml, got %s", gotRef)
				}
				if !reflect.DeepEqual(got, WorkflowGraphMsg{Ref: "/tmp/wf.yaml", Output: "graph TD\nA-->B"}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_return_dry_run_msg_when_running_workflow_dry_run",
			run: func(t *testing.T) {
				t.Helper()

				wantInputs := map[string]any{"name": "demo"}
				wantVars := map[string]any{"env": "test"}
				var gotRef string
				var gotInputs map[string]any
				var gotVars map[string]any
				fake := &client.FakeClient{
					DryRunWorkflowFunc: func(ctx context.Context, ref string, inputs, vars map[string]any) (string, error) {
						gotRef = ref
						gotInputs = inputs
						gotVars = vars
						return `{"workflow":"demo"}`, nil
					},
				}

				got := dryRunWorkflowCmd(fake, "/tmp/wf.yaml", wantInputs, wantVars)()
				if gotRef != "/tmp/wf.yaml" {
					t.Fatalf("expected workflow ref /tmp/wf.yaml, got %s", gotRef)
				}
				if !reflect.DeepEqual(gotInputs, wantInputs) || !reflect.DeepEqual(gotVars, wantVars) {
					t.Fatalf("unexpected dry-run arguments: inputs=%v vars=%v", gotInputs, gotVars)
				}
				if !reflect.DeepEqual(got, WorkflowDryRunMsg{Ref: "/tmp/wf.yaml", Output: `{"workflow":"demo"}`}) {
					t.Fatalf("unexpected message: %#v", got)
				}
			},
		},
		{
			name: "should_surface_errors_when_client_returns_one",
			run: func(t *testing.T) {
				t.Helper()

				fake := &client.FakeClient{
					ListRunsFunc: func(ctx context.Context) ([]client.RunSummary, error) {
						return nil, errors.New("boom")
					},
				}

				got := fetchRunsCmd(fake)()
				msg, ok := got.(RunsListMsg)
				if !ok {
					t.Fatalf("expected RunsListMsg, got %T", got)
				}
				if msg.Err == nil {
					t.Fatal("expected error to be preserved in message")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}
