package chatagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/daemon"
)

type startErrorRecorder struct {
	err error
}

func (r *startErrorRecorder) Start(context.Context, string, any) (string, error) {
	return "", r.err
}

func (r *startErrorRecorder) Finish(context.Context, string, ToolCallStatus, any, string) error {
	return nil
}

type errorProjectReader struct {
	listErr   error
	readErr   error
	searchErr error
}

func (r *errorProjectReader) List(string) ([]ProjectEntry, error) {
	return nil, r.listErr
}

func (r *errorProjectReader) Read(string) (ProjectFile, error) {
	return ProjectFile{}, r.readErr
}

func (r *errorProjectReader) Search(string, string) ([]SearchMatch, error) {
	return nil, r.searchErr
}

func TestShouldBuildToolsWhenEnvironmentIsNil(t *testing.T) {
	tools := BuildTools(nil)
	if got := len(tools); got != 13 {
		t.Fatalf("expected 13 tools, got %d", got)
	}
	if tool := findTool(t, tools, "agentflow.ask_environment"); tool.Name != "agentflow.ask_environment" {
		t.Fatalf("unexpected tool: %+v", tool)
	}
}

func TestShouldBypassRecorderWhenItIsMissing(t *testing.T) {
	tool := Tool{
		Name: "demo",
		Invoke: func(context.Context, json.RawMessage) (any, error) {
			return "ok", nil
		},
	}

	for _, env := range []*ToolEnvironment{nil, &ToolEnvironment{}} {
		t.Run(fmt.Sprintf("env_%v", env == nil), func(t *testing.T) {
			wrapped := WithRecorder(env, tool)
			result, err := wrapped.Invoke(context.Background(), nil)
			if err != nil {
				t.Fatalf("invoke: %v", err)
			}
			if result.(string) != "ok" {
				t.Fatalf("unexpected result: %#v", result)
			}
		})
	}
}

func TestShouldWrapToolInvokeWhenRecorderStartFails(t *testing.T) {
	fn := func(context.Context, json.RawMessage) (any, error) {
		return "should not run", nil
	}
	wrapped := wrapToolInvoke(&startErrorRecorder{err: errors.New("boom")}, "demo", fn)
	_, err := wrapped(context.Background(), json.RawMessage(`{"ignored":true}`))
	if err == nil || !strings.Contains(err.Error(), "record tool start") {
		t.Fatalf("expected wrapped start error, got %v", err)
	}
}

func TestShouldDecodeToolInputWhenRawIsEmptyNullValidOrUnknown(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var out struct {
			Name string `json:"name"`
		}
		if err := decodeToolInput(nil, &out); err != nil {
			t.Fatalf("decode empty: %v", err)
		}
		if out.Name != "" {
			t.Fatalf("expected zero value, got %q", out.Name)
		}
	})

	t.Run("null", func(t *testing.T) {
		var out struct {
			Name string `json:"name"`
		}
		if err := decodeToolInput(json.RawMessage("null"), &out); err != nil {
			t.Fatalf("decode null: %v", err)
		}
	})

	t.Run("valid", func(t *testing.T) {
		var out struct {
			Name string `json:"name"`
		}
		if err := decodeToolInput(json.RawMessage(`{"name":"agentflow"}`), &out); err != nil {
			t.Fatalf("decode valid: %v", err)
		}
		if out.Name != "agentflow" {
			t.Fatalf("unexpected name: %q", out.Name)
		}
	})

	t.Run("unknown_field", func(t *testing.T) {
		var out struct {
			Name string `json:"name"`
		}
		err := decodeToolInput(json.RawMessage(`{"name":"agentflow","extra":1}`), &out)
		if err == nil || !strings.Contains(err.Error(), "decode tool input") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})
}

func TestShouldRejectUnknownFieldsInToolInputs(t *testing.T) {
	tests := []struct {
		name string
		tool Tool
		raw  string
	}{
		{name: "list_projects", tool: findTool(t, BuildTools(&ToolEnvironment{Projects: &fakeProjects{}}), "agentflow.list_projects"), raw: `{"unexpected":true}`},
		{name: "list_workflows", tool: findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.list_workflows"), raw: `{"unexpected":true}`},
		{name: "list_runs", tool: findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.list_runs"), raw: `{"unexpected":true}`},
		{name: "describe_workflow", tool: findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.describe_workflow"), raw: `{"workflow":"build","unexpected":true}`},
		{name: "run_workflow", tool: findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.run_workflow"), raw: `{"workflow_ref":"build","unexpected":true}`},
		{name: "inspect_workflow", tool: findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.inspect_workflow"), raw: `{"run_id":"r1","unexpected":true}`},
		{name: "read_project", tool: findTool(t, BuildTools(&ToolEnvironment{ProjectReader: NewProjectReader(t.TempDir())}), "agentflow.read_project"), raw: `{"operation":"list","unexpected":true}`},
		{name: "ask_environment", tool: findTool(t, BuildTools(&ToolEnvironment{Providers: ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": &fakeProvider{}}), EnabledProviders: []string{"codex"}}), "agentflow.ask_environment"), raw: `{"provider":"codex","prompt":"hello","unexpected":true}`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.tool.Invoke(context.Background(), json.RawMessage(tc.raw))
			if err == nil || !strings.Contains(err.Error(), "decode tool input") {
				t.Fatalf("expected decode error, got %v", err)
			}
		})
	}
}

func TestShouldReportProviderEnabledWhenListIsEmptyOrTrimmed(t *testing.T) {
	tests := []struct {
		name     string
		enabled  []string
		provider string
		want     bool
	}{
		{name: "empty list enables all", want: true, provider: "codex"},
		{name: "trimmed match", enabled: []string{"  CoDeX  "}, provider: "codex", want: true},
		{name: "missing provider", enabled: []string{"claude"}, provider: "codex", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := providerEnabled(tc.enabled, tc.provider); got != tc.want {
				t.Fatalf("providerEnabled(%v, %q) = %v, want %v", tc.enabled, tc.provider, got, tc.want)
			}
		})
	}
}

func TestShouldListProjectsWhenClientIsMissingOrFails(t *testing.T) {
	t.Run("missing_client", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.list_projects")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "project client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}
	})

	t.Run("client_error", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Projects: &fakeProjects{err: errors.New("boom")}}), "agentflow.list_projects")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "list projects: boom") {
			t.Fatalf("expected wrapped list error, got %v", err)
		}
	})
}

func TestShouldListWorkflowsWhenLocalAndDaemonSourcesVary(t *testing.T) {
	t.Run("empty_sources_return_empty_list", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.list_workflows")
		result, err := tool.Invoke(context.Background(), nil)
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		out := result.(listWorkflowsOutput)
		if out.Definitions == nil || len(out.Definitions) != 0 {
			t.Fatalf("expected empty definitions, got %+v", out.Definitions)
		}
	})

	t.Run("local_scan_error_is_returned", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".agentflow"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".agentflow", "workflows"), []byte("not a directory"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		tool := findTool(t, BuildTools(&ToolEnvironment{ProjectPath: dir}), "agentflow.list_workflows")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "read workflow definitions") {
			t.Fatalf("expected local scan error, got %v", err)
		}
	})

	t.Run("daemon_error_is_returned", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Definitions: &fakeDefinitions{err: errors.New("boom")}}), "agentflow.list_workflows")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "list workflow definitions: boom") {
			t.Fatalf("expected daemon list error, got %v", err)
		}
	})
}

func TestShouldListRunsWhenClientIsMissingOrFails(t *testing.T) {
	t.Run("missing_client", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.list_runs")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "workflow run client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}
	})

	t.Run("backend_error", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{listErr: errors.New("boom")}}), "agentflow.list_runs")
		_, err := tool.Invoke(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "list workflow runs: boom") {
			t.Fatalf("expected wrapped list error, got %v", err)
		}
	})
}

func TestShouldDescribeWorkflowWhenReferenceOrClientAreMissing(t *testing.T) {
	t.Run("missing_reference", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.describe_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"   "}`))
		if err == nil || !strings.Contains(err.Error(), "workflow is required") {
			t.Fatalf("expected workflow required error, got %v", err)
		}
	})

	t.Run("missing_definition_client", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.describe_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"build"}`))
		if err == nil || !strings.Contains(err.Error(), "workflow definition client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}
	})

	t.Run("daemon_error", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Definitions: &fakeDefinitions{err: errors.New("boom")}}), "agentflow.describe_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"build"}`))
		if err == nil || !strings.Contains(err.Error(), "describe workflow build: boom") {
			t.Fatalf("expected wrapped daemon error, got %v", err)
		}
	})

	t.Run("daemon_success_reports_required_inputs", func(t *testing.T) {
		defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{Inputs: map[string]workflow.InputSpec{"query": {Type: "string", Required: true}}}}}
		tool := findTool(t, BuildTools(&ToolEnvironment{Definitions: defs}), "agentflow.describe_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"build"}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		out := result.(describeWorkflowOutput)
		if len(out.RequiredInputs) != 1 || out.RequiredInputs[0] != "query" {
			t.Fatalf("unexpected required inputs: %+v", out.RequiredInputs)
		}
	})

	t.Run("local_describe_error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "workflows"), 0o755); err != nil {
			t.Fatalf("mkdir workflows: %v", err)
		}
		badPath := filepath.Join(dir, ".agentflow", "workflows", "bad.yaml")
		if err := os.WriteFile(badPath, []byte("name: bad\nversion: v1\ninputs:\n  x: [\n"), 0o644); err != nil {
			t.Fatalf("write workflow: %v", err)
		}
		tool := findTool(t, BuildTools(&ToolEnvironment{ProjectPath: dir}), "agentflow.describe_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(fmt.Sprintf(`{"workflow":%q}`, badPath)))
		if err == nil || !strings.Contains(err.Error(), "describe workflow") {
			t.Fatalf("expected local describe error, got %v", err)
		}
	})
}

func TestShouldRunWorkflowWhenDefinitionOrRunClientBehaviorVaries(t *testing.T) {
	t.Run("missing_run_client", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.run_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"build"}`))
		if err == nil || !strings.Contains(err.Error(), "workflow run client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}
	})

	t.Run("definition_client_error", func(t *testing.T) {
		env := &ToolEnvironment{Runs: &fakeRuns{}, Definitions: &fakeDefinitions{err: errors.New("boom")}}
		tool := findTool(t, BuildTools(env), "agentflow.run_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"build"}`))
		if err == nil || !strings.Contains(err.Error(), "load workflow definition build: boom") {
			t.Fatalf("expected wrapped definition error, got %v", err)
		}
	})

	t.Run("daemon_definition_is_used", func(t *testing.T) {
		runs := &fakeRuns{runResp: daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "r1"}}}
		defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{Spec: workflow.WorkflowSpec{Inputs: map[string]workflow.InputSpec{"query": {Type: "string", Required: true}}}}}}
		env := &ToolEnvironment{Runs: runs, Definitions: defs, ProjectPath: "/abs/project"}
		tool := findTool(t, BuildTools(env), "agentflow.run_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"build","inputs":{"query":"hello"},"vars":{"mode":"test"},"tag":"nightly","dry_run":true}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if runs.runReq.WorkflowRef != "build" {
			t.Fatalf("workflow_ref: %q", runs.runReq.WorkflowRef)
		}
		if runs.runReq.Inputs["query"] != "hello" {
			t.Fatalf("inputs: %+v", runs.runReq.Inputs)
		}
		if runs.runReq.Vars["mode"] != "test" || runs.runReq.Tag != "nightly" || !runs.runReq.DryRun {
			t.Fatalf("unexpected request: %+v", runs.runReq)
		}
		if runs.runReq.WorkingDir != "/abs/project" {
			t.Fatalf("working dir: %q", runs.runReq.WorkingDir)
		}
		if result.(runWorkflowOutput).Run.ID != "r1" {
			t.Fatalf("unexpected run output: %+v", result)
		}
	})

	t.Run("invalid_input_value_is_rejected", func(t *testing.T) {
		runs := &fakeRuns{}
		defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{Spec: workflow.WorkflowSpec{Inputs: map[string]workflow.InputSpec{"query": {Type: "string", Required: true}}}}}}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs, Definitions: defs}), "agentflow.run_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"build","inputs":{"query":1}}`))
		if err == nil || !strings.Contains(err.Error(), `run workflow build: input "query"`) {
			t.Fatalf("expected validation error, got %v", err)
		}
	})
}

func TestShouldInspectWorkflowWhenOptionalSectionsAreIncludedOrFail(t *testing.T) {
	t.Run("missing_run_client", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1"}`))
		if err == nil || !strings.Contains(err.Error(), "workflow run client is not configured") {
			t.Fatalf("expected missing client error, got %v", err)
		}
	})

	t.Run("missing_run_id", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"   "}`))
		if err == nil || !strings.Contains(err.Error(), "run_id is required") {
			t.Fatalf("expected run_id error, got %v", err)
		}
	})

	t.Run("inspect_error_is_returned", func(t *testing.T) {
		runs := &fakeRuns{inspectErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1"}`))
		if err == nil || !strings.Contains(err.Error(), "inspect run r1: boom") {
			t.Fatalf("expected inspect error, got %v", err)
		}
	})

	t.Run("timeline_limit_defaults_to_50", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, timelineResp: daemon.WorkflowTimelineResponse{RunID: "r1"}}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_timeline":true}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if runs.timelineLimit != 50 {
			t.Fatalf("expected default timeline limit 50, got %d", runs.timelineLimit)
		}
		if result.(inspectWorkflowOutput).Timeline == nil {
			t.Fatalf("expected timeline output")
		}
	})

	t.Run("timeline_limit_uses_explicit_value", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, timelineResp: daemon.WorkflowTimelineResponse{RunID: "r1"}}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_timeline":true,"timeline_limit":12}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if runs.timelineLimit != 12 {
			t.Fatalf("expected explicit timeline limit 12, got %d", runs.timelineLimit)
		}
	})

	t.Run("summary_missing_file_is_ignored", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, summaryErr: os.ErrNotExist}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_summary":true}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(inspectWorkflowOutput).Summary != nil {
			t.Fatalf("expected missing summary to be ignored")
		}
	})

	t.Run("summary_json_error_is_ignored", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, summaryErr: errors.New("open /tmp/summary.json: permission denied")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_summary":true}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(inspectWorkflowOutput).Summary != nil {
			t.Fatalf("expected summary.json error to be ignored")
		}
	})

	t.Run("summary_other_error_is_returned", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, summaryErr: errors.New("corrupt metadata")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_summary":true}`))
		if err == nil || !strings.Contains(err.Error(), "summary r1: corrupt metadata") {
			t.Fatalf("expected summary error, got %v", err)
		}
	})

	t.Run("include_timeline_nodes_and_artifacts", func(t *testing.T) {
		runs := &fakeRuns{
			inspectResp:   daemon.WorkflowInspectResponse{RunID: "r1"},
			timelineResp:  daemon.WorkflowTimelineResponse{RunID: "r1"},
			nodesResp:     daemon.WorkflowNodesResponse{RunID: "r1"},
			artifactsResp: daemon.WorkflowArtifactsResponse{RunID: "r1"},
			summaryResp:   daemon.WorkflowSummaryResponse{RunID: "r1"},
		}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_timeline":true,"include_nodes":true,"include_summary":true,"include_artifacts":true}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		out := result.(inspectWorkflowOutput)
		if out.Timeline == nil || out.Nodes == nil || out.Summary == nil || out.Artifacts == nil {
			t.Fatalf("expected all optional sections, got %+v", out)
		}
	})

	t.Run("timeline_error_is_returned", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, timelineErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_timeline":true}`))
		if err == nil || !strings.Contains(err.Error(), "timeline r1: boom") {
			t.Fatalf("expected timeline error, got %v", err)
		}
	})

	t.Run("nodes_error_is_returned", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, nodesErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_nodes":true}`))
		if err == nil || !strings.Contains(err.Error(), "nodes r1: boom") {
			t.Fatalf("expected nodes error, got %v", err)
		}
	})

	t.Run("artifacts_error_is_returned", func(t *testing.T) {
		runs := &fakeRuns{inspectResp: daemon.WorkflowInspectResponse{RunID: "r1"}, artifactsErr: errors.New("boom")}
		tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_artifacts":true}`))
		if err == nil || !strings.Contains(err.Error(), "artifacts r1: boom") {
			t.Fatalf("expected artifacts error, got %v", err)
		}
	})
}

func TestShouldReadProjectWhenReaderIsMissingOrOperationIsUnsupported(t *testing.T) {
	t.Run("missing_reader", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.read_project")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"list"}`))
		if err == nil || !strings.Contains(err.Error(), "project reader is not configured") {
			t.Fatalf("expected missing reader error, got %v", err)
		}
	})

	t.Run("empty_operation_defaults_to_list", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		tool := findTool(t, BuildTools(&ToolEnvironment{ProjectReader: NewProjectReader(dir)}), "agentflow.read_project")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"path":""}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(readProjectOutput).Operation != "list" {
			t.Fatalf("expected list operation, got %+v", result)
		}
	})

	t.Run("unsupported_operation", func(t *testing.T) {
		dir := t.TempDir()
		tool := findTool(t, BuildTools(&ToolEnvironment{ProjectReader: NewProjectReader(dir)}), "agentflow.read_project")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"delete"}`))
		if err == nil || !strings.Contains(err.Error(), "unsupported operation \"delete\"") {
			t.Fatalf("expected unsupported operation error, got %v", err)
		}
	})

	t.Run("reader_errors_are_returned", func(t *testing.T) {
		reader := NewProjectReader("")
		tool := findTool(t, BuildTools(&ToolEnvironment{ProjectReader: reader}), "agentflow.read_project")

		if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"list"}`)); err == nil || !strings.Contains(err.Error(), "project: root is not configured") {
			t.Fatalf("expected list error, got %v", err)
		}
		if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"read","path":"file.txt"}`)); err == nil || !strings.Contains(err.Error(), "project: root is not configured") {
			t.Fatalf("expected read error, got %v", err)
		}
		if _, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"search","path":"","query":"needle"}`)); err == nil || !strings.Contains(err.Error(), "project: root is not configured") {
			t.Fatalf("expected search error, got %v", err)
		}
	})
}

func TestShouldAskEnvironmentWhenRegistryOrInputsAreInvalid(t *testing.T) {
	t.Run("missing_registry", func(t *testing.T) {
		tool := findTool(t, BuildTools(&ToolEnvironment{}), "agentflow.ask_environment")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"hello"}`))
		if err == nil || !strings.Contains(err.Error(), "agent provider registry is not configured") {
			t.Fatalf("expected missing registry error, got %v", err)
		}
	})

	t.Run("blank_provider", func(t *testing.T) {
		registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": &fakeProvider{}})
		tool := findTool(t, BuildTools(&ToolEnvironment{Providers: registry}), "agentflow.ask_environment")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"   ","prompt":"hello"}`))
		if err == nil || !strings.Contains(err.Error(), "provider is required") {
			t.Fatalf("expected provider required error, got %v", err)
		}
	})

	t.Run("blank_prompt", func(t *testing.T) {
		registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": &fakeProvider{}})
		tool := findTool(t, BuildTools(&ToolEnvironment{Providers: registry, EnabledProviders: []string{"codex"}}), "agentflow.ask_environment")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"   "}`))
		if err == nil || !strings.Contains(err.Error(), "prompt is required") {
			t.Fatalf("expected prompt required error, got %v", err)
		}
	})

	t.Run("context_is_prefixed_to_prompt", func(t *testing.T) {
		provider := &fakeProvider{result: ports.AgentResult{Text: "answer"}}
		registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": provider})
		tool := findTool(t, BuildTools(&ToolEnvironment{Providers: registry, EnabledProviders: []string{"codex"}, ProjectPath: "/abs/project"}), "agentflow.ask_environment")
		result, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"what is this","context":"useful context","model":"gpt-4","system":"system prompt"}`))
		if err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if result.(askEnvironmentOutput).Text != "answer" {
			t.Fatalf("unexpected result: %+v", result)
		}
		if provider.received.Prompt != "useful context\n\nwhat is this" {
			t.Fatalf("unexpected prompt: %q", provider.received.Prompt)
		}
		if provider.received.Model != "gpt-4" || provider.received.System != "system prompt" {
			t.Fatalf("unexpected request: %+v", provider.received)
		}
		if provider.received.WorkingDir != "/abs/project" {
			t.Fatalf("unexpected working dir: %q", provider.received.WorkingDir)
		}
		if provider.received.Sandbox != (workflow.SandboxSpec{Mode: "read-only"}) {
			t.Fatalf("unexpected sandbox: %+v", provider.received.Sandbox)
		}
	})

	t.Run("provider_run_error_is_wrapped", func(t *testing.T) {
		provider := &fakeProvider{err: errors.New("boom")}
		registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": provider})
		tool := findTool(t, BuildTools(&ToolEnvironment{Providers: registry, EnabledProviders: []string{"codex"}}), "agentflow.ask_environment")
		_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"hello"}`))
		if err == nil || !strings.Contains(err.Error(), "ask codex: boom") {
			t.Fatalf("expected wrapped provider error, got %v", err)
		}
	})
}
