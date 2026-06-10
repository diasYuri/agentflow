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
	"time"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/daemon"
)

type fakeDefinitions struct {
	resp daemon.WorkflowDefinitionsResponse
	def  daemon.WorkflowDefinitionResponse
	err  error
}

func (f *fakeDefinitions) ListWorkflowDefinitions(_ context.Context) (daemon.WorkflowDefinitionsResponse, error) {
	return f.resp, f.err
}

func (f *fakeDefinitions) WorkflowDefinition(_ context.Context, _ string) (daemon.WorkflowDefinitionResponse, error) {
	return f.def, f.err
}

type fakeRuns struct {
	runReq         daemon.RunWorkflowRequest
	runResp        daemon.RunWorkflowResponse
	runErr         error
	listErr        error
	inspectErr     error
	timelineErr    error
	nodesErr       error
	listResp       daemon.ListWorkflowsResponse
	inspectResp    daemon.WorkflowInspectResponse
	timelineResp   daemon.WorkflowTimelineResponse
	nodesResp      daemon.WorkflowNodesResponse
	summaryResp    daemon.WorkflowSummaryResponse
	summaryErr     error
	artifactsResp  daemon.WorkflowArtifactsResponse
	artifactsErr   error
	statusErr      error
	timelineLimit  int
	recordedRunIDs []string
}

func (f *fakeRuns) RunWorkflow(_ context.Context, req daemon.RunWorkflowRequest) (daemon.RunWorkflowResponse, error) {
	f.runReq = req
	return f.runResp, f.runErr
}

func (f *fakeRuns) ListWorkflows(_ context.Context) (daemon.ListWorkflowsResponse, error) {
	if f.listErr != nil {
		return daemon.ListWorkflowsResponse{}, f.listErr
	}
	return f.listResp, nil
}

func (f *fakeRuns) WorkflowStatus(_ context.Context, runID string) (daemon.RunWorkflowResponse, error) {
	f.recordedRunIDs = append(f.recordedRunIDs, runID)
	if f.statusErr != nil {
		return daemon.RunWorkflowResponse{}, f.statusErr
	}
	return f.runResp, nil
}

func (f *fakeRuns) WorkflowInspect(_ context.Context, runID string) (daemon.WorkflowInspectResponse, error) {
	f.recordedRunIDs = append(f.recordedRunIDs, runID)
	if f.inspectErr != nil {
		return daemon.WorkflowInspectResponse{}, f.inspectErr
	}
	return f.inspectResp, nil
}

func (f *fakeRuns) WorkflowTimeline(_ context.Context, runID string, _ int, limit int) (daemon.WorkflowTimelineResponse, error) {
	f.recordedRunIDs = append(f.recordedRunIDs, runID)
	f.timelineLimit = limit
	if f.timelineErr != nil {
		return daemon.WorkflowTimelineResponse{}, f.timelineErr
	}
	return f.timelineResp, nil
}

func (f *fakeRuns) WorkflowNodes(_ context.Context, runID string) (daemon.WorkflowNodesResponse, error) {
	if f.nodesErr != nil {
		return daemon.WorkflowNodesResponse{}, f.nodesErr
	}
	return f.nodesResp, nil
}

func (f *fakeRuns) WorkflowSummary(_ context.Context, runID string) (daemon.WorkflowSummaryResponse, error) {
	if f.summaryErr != nil {
		return daemon.WorkflowSummaryResponse{}, f.summaryErr
	}
	return f.summaryResp, nil
}

func (f *fakeRuns) WorkflowArtifacts(_ context.Context, runID string) (daemon.WorkflowArtifactsResponse, error) {
	if f.artifactsErr != nil {
		return daemon.WorkflowArtifactsResponse{}, f.artifactsErr
	}
	return f.artifactsResp, nil
}

type fakeProjects struct {
	projects []app.Project
	err      error
}

func (f *fakeProjects) List() ([]app.Project, error) {
	return f.projects, f.err
}

type fakeSchedules struct {
	schedules []app.Schedule
	addErr    error
	getErr    error
	listErr   error
	removeErr error
	updateErr error
}

func (f *fakeSchedules) List() ([]app.Schedule, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]app.Schedule(nil), f.schedules...), nil
}

func (f *fakeSchedules) Add(schedule app.Schedule) (app.Schedule, error) {
	if f.addErr != nil {
		return app.Schedule{}, f.addErr
	}
	f.schedules = append(f.schedules, schedule)
	return schedule, nil
}

func (f *fakeSchedules) Remove(id string) error {
	if f.removeErr != nil {
		return f.removeErr
	}
	for i, schedule := range f.schedules {
		if schedule.ID == id {
			f.schedules = append(f.schedules[:i], f.schedules[i+1:]...)
			return nil
		}
	}
	return errors.New("not found")
}

func (f *fakeSchedules) Get(id string) (app.Schedule, error) {
	if f.getErr != nil {
		return app.Schedule{}, f.getErr
	}
	for _, schedule := range f.schedules {
		if schedule.ID == id {
			return schedule, nil
		}
	}
	return app.Schedule{}, errors.New("not found")
}

func (f *fakeSchedules) Update(schedule app.Schedule) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	for i := range f.schedules {
		if f.schedules[i].ID == schedule.ID {
			f.schedules[i] = schedule
			return nil
		}
	}
	return errors.New("not found")
}

type fakeScheduleDispatcher struct {
	dispatched []app.Schedule
	err        error
}

func (f *fakeScheduleDispatcher) Dispatch(_ context.Context, schedule app.Schedule) error {
	if f.err != nil {
		return f.err
	}
	f.dispatched = append(f.dispatched, schedule)
	return nil
}

type fakeProvider struct {
	received ports.AgentRequest
	result   ports.AgentResult
	err      error
}

func (f *fakeProvider) Run(_ context.Context, req ports.AgentRequest) (ports.AgentResult, error) {
	f.received = req
	return f.result, f.err
}

type recordedCall struct {
	name     string
	status   ToolCallStatus
	err      string
	response any
}

type fakeRecorder struct {
	calls    []recordedCall
	startErr error
}

func (f *fakeRecorder) Start(_ context.Context, name string, _ any) (string, error) {
	if f.startErr != nil {
		return "", f.startErr
	}
	id := "tc-" + name
	f.calls = append(f.calls, recordedCall{name: name, status: ToolCallRunning})
	return id, nil
}

func (f *fakeRecorder) Finish(_ context.Context, _ string, status ToolCallStatus, response any, errMsg string) error {
	if len(f.calls) == 0 {
		return errors.New("finish without start")
	}
	last := &f.calls[len(f.calls)-1]
	last.status = status
	last.err = errMsg
	last.response = response
	return nil
}

func findTool(t *testing.T, tools []Tool, name string) Tool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found", name)
	return Tool{}
}

func TestBuildToolsListsExpectedTools(t *testing.T) {
	tools := BuildTools(&ToolEnvironment{})
	if len(tools) != 13 {
		t.Fatalf("expected 13 tools, got %d", len(tools))
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	want := []string{"agentflow.list_projects", "agentflow.list_workflows", "agentflow.list_runs", "agentflow.schedule_list", "agentflow.schedule_add", "agentflow.schedule_remove", "agentflow.schedule_tick", "agentflow.describe_workflow", "agentflow.run_workflow", "agentflow.workflow_status", "agentflow.inspect_workflow", "agentflow.read_project", "agentflow.ask_environment"}
	for _, n := range want {
		if !names[n] {
			t.Fatalf("missing tool %q", n)
		}
	}
}

func TestListProjectsReturnsConfiguredProjects(t *testing.T) {
	env := &ToolEnvironment{Projects: &fakeProjects{projects: []app.Project{{Name: "agentflow", Path: "/repo"}}}}
	tool := findTool(t, BuildTools(env), "agentflow.list_projects")
	result, err := tool.Invoke(context.Background(), nil)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(listProjectsOutput)
	if len(out.Projects) != 1 || out.Projects[0].Name != "agentflow" {
		t.Fatalf("projects: %+v", out.Projects)
	}
}

func TestListWorkflowsListsLocalProjectDefinitions(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "samples", "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir samples workflows: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "workflows", "build.yaml"), []byte("name: build\nversion: v1\ndescription: local build\nnodes: []\n"), 0o644); err != nil {
		t.Fatalf("write build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "samples", "workflows", "lint.yaml"), []byte("name: lint\nversion: v1\ndescription: sample lint\nnodes: []\n"), 0o644); err != nil {
		t.Fatalf("write lint: %v", err)
	}
	env := &ToolEnvironment{ProjectPath: dir}
	tool := findTool(t, BuildTools(env), "agentflow.list_workflows")
	result, err := tool.Invoke(context.Background(), nil)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(listWorkflowsOutput)
	if len(out.Definitions) != 2 {
		t.Fatalf("definitions: %+v", out.Definitions)
	}
	if out.Definitions[0].Name != "build" || out.Definitions[1].Name != "lint" {
		t.Fatalf("unexpected ordering: %+v", out.Definitions)
	}
}

func TestListWorkflowsFallsBackToDaemonDefinitions(t *testing.T) {
	defs := &fakeDefinitions{resp: daemon.WorkflowDefinitionsResponse{Definitions: []daemon.WorkflowDefinitionSummary{{ID: "wf1", Name: "Build"}}}}
	env := &ToolEnvironment{Definitions: defs}
	tool := findTool(t, BuildTools(env), "agentflow.list_workflows")
	result, err := tool.Invoke(context.Background(), nil)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(listWorkflowsOutput)
	if len(out.Definitions) != 1 || out.Definitions[0].Name != "Build" {
		t.Fatalf("definitions: %+v", out.Definitions)
	}
}

func TestListRunsReturnsRuns(t *testing.T) {
	runs := &fakeRuns{listResp: daemon.ListWorkflowsResponse{Runs: []daemon.WorkflowRun{{ID: "r1"}}}}
	env := &ToolEnvironment{Runs: runs}
	tool := findTool(t, BuildTools(env), "agentflow.list_runs")
	result, err := tool.Invoke(context.Background(), nil)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(listRunsOutput)
	if len(out.Runs) != 1 || out.Runs[0].ID != "r1" {
		t.Fatalf("runs: %+v", out.Runs)
	}
}

func TestToolDescriptionsSeparateProjectsDefinitionsAndRuns(t *testing.T) {
	tools := BuildTools(&ToolEnvironment{})
	listProjects := findTool(t, tools, "agentflow.list_projects")
	if !strings.Contains(listProjects.Description, "projects") || strings.Contains(listProjects.Description, "workflow runs") {
		t.Fatalf("project description is ambiguous: %q", listProjects.Description)
	}
	listWorkflows := findTool(t, tools, "agentflow.list_workflows")
	for _, want := range []string{"workflow definitions", "which workflows can I run", "prefers local project files", "never returns workflow runs"} {
		if !strings.Contains(listWorkflows.Description, want) {
			t.Fatalf("workflow description missing %q: %q", want, listWorkflows.Description)
		}
	}
	if properties := listWorkflows.Parameters["properties"].(map[string]any); len(properties) != 0 {
		t.Fatalf("list_workflows should not accept run parameters: %+v", properties)
	}
	listRuns := findTool(t, tools, "agentflow.list_runs")
	for _, want := range []string{"workflow runs", "execution history", "not for available workflow definitions"} {
		if !strings.Contains(listRuns.Description, want) {
			t.Fatalf("run description missing %q: %q", want, listRuns.Description)
		}
	}
	listSchedules := findTool(t, tools, "agentflow.schedule_list")
	for _, want := range []string{"workflow schedules"} {
		if !strings.Contains(listSchedules.Description, want) {
			t.Fatalf("schedule description missing %q: %q", want, listSchedules.Description)
		}
	}
}

func TestScheduleToolsListAddRemoveAndTick(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	if err := os.MkdirAll(filepath.Join(tmp, ".agentflow"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	registry := &fakeSchedules{}
	toolEnv := &ToolEnvironment{
		ProjectPath: "/abs/project",
		Schedules:   registry,
	}

	wf := filepath.Join(tmp, "workflow.yaml")
	if err := os.WriteFile(wf, []byte("name: demo\n"), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	addTool := findTool(t, BuildTools(toolEnv), "agentflow.schedule_add")
	addInput := fmt.Sprintf(`{"workflow_ref":%q,"every":"15m","tag":"nightly"}`, wf)
	addResult, err := addTool.Invoke(ctx, json.RawMessage(addInput))
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	added := addResult.(scheduleAddOutput).Schedule
	if added.ScheduleType != "every" || added.Every != "15m0s" {
		t.Fatalf("unexpected schedule: %+v", added)
	}
	if added.WorkingDir != "/abs/project" {
		t.Fatalf("expected project working dir, got %q", added.WorkingDir)
	}

	listTool := findTool(t, BuildTools(toolEnv), "agentflow.schedule_list")
	listResult, err := listTool.Invoke(ctx, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := listResult.(scheduleListOutput).Schedules; len(got) != 1 || got[0].ID != added.ID {
		t.Fatalf("unexpected schedules: %+v", got)
	}

	removeTool := findTool(t, BuildTools(toolEnv), "agentflow.schedule_remove")
	removeInput := fmt.Sprintf(`{"id":%q}`, added.ID)
	removeResult, err := removeTool.Invoke(ctx, json.RawMessage(removeInput))
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if removeResult.(scheduleRemoveOutput).Schedule.ID != added.ID {
		t.Fatalf("unexpected removed schedule: %+v", removeResult)
	}
	if got := len(registry.schedules); got != 0 {
		t.Fatalf("expected empty registry after remove, got %d", got)
	}

	registry.schedules = []app.Schedule{{
		ID:           "schedule-1",
		WorkflowRef:  wf,
		ScheduleType: "every",
		Every:        "1m0s",
		CreatedAt:    time.Now().UTC().Add(-2 * time.Minute),
		UpdatedAt:    time.Now().UTC().Add(-2 * time.Minute),
		Enabled:      true,
		NextRunAt:    time.Now().UTC().Add(-1 * time.Minute),
		WorkingDir:   "/abs/project",
	}}
	dispatcher := &fakeScheduleDispatcher{}
	oldDispatcher := newScheduleDispatcher
	newScheduleDispatcher = func() scheduleDispatcher { return dispatcher }
	t.Cleanup(func() { newScheduleDispatcher = oldDispatcher })

	tickTool := findTool(t, BuildTools(toolEnv), "agentflow.schedule_tick")
	tickResult, err := tickTool.Invoke(ctx, nil)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	out := tickResult.(scheduleTickOutput)
	if len(out.Dispatched) != 1 || out.Dispatched[0].ID != "schedule-1" {
		t.Fatalf("unexpected tick output: %+v", out)
	}
	if len(dispatcher.dispatched) != 1 || dispatcher.dispatched[0].ID != "schedule-1" {
		t.Fatalf("dispatcher not called: %+v", dispatcher.dispatched)
	}
}

func TestDescribeWorkflowReturnsInputsOutputsAndGraph(t *testing.T) {
	defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{
		ID:    "wf1",
		Name:  "build",
		Graph: "graph TD\n  start\n",
		Inputs: map[string]workflow.InputSpec{
			"query": {Type: "string", Required: true},
		},
		Outputs: map[string]workflow.OutputSpec{
			"summary": {Type: "string"},
		},
	}}}
	tool := findTool(t, BuildTools(&ToolEnvironment{Definitions: defs}), "agentflow.describe_workflow")
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"build"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(describeWorkflowOutput)
	if out.Definition.Inputs["query"].Type != "string" || out.Definition.Outputs["summary"].Type != "string" {
		t.Fatalf("missing definition metadata: %+v", out.Definition)
	}
	if !strings.Contains(out.Definition.Graph, "graph TD") {
		t.Fatalf("missing graph: %q", out.Definition.Graph)
	}
}

func TestWorkflowStatusReturnsRunSnapshot(t *testing.T) {
	runs := &fakeRuns{runResp: daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "r1", Status: "running", Workflow: "build"}}}
	tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.workflow_status")
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(workflowStatusOutput)
	if out.Run.ID != "r1" || out.Run.Status != "running" {
		t.Fatalf("unexpected status output: %+v", out.Run)
	}
}

func TestDescribeWorkflowResolvesLocalProjectWorkflowByName(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "workflows", "feat-v2.yaml"), []byte("name: feat-v2\nversion: v2\ndescription: local feat\nnodes: []\n"), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	tool := findTool(t, BuildTools(&ToolEnvironment{ProjectPath: dir}), "agentflow.describe_workflow")
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"feat-v2"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(describeWorkflowOutput)
	if out.Definition.Name != "feat-v2" {
		t.Fatalf("unexpected workflow name: %+v", out.Definition)
	}
	if out.Definition.ID != filepath.Join(dir, ".agentflow", "workflows", "feat-v2.yaml") {
		t.Fatalf("unexpected workflow path: %q", out.Definition.ID)
	}
	if !strings.Contains(out.Definition.Graph, "graph TD") {
		t.Fatalf("missing graph: %q", out.Definition.Graph)
	}
}

func TestRunWorkflowPassesWorkingDirFromProjectPath(t *testing.T) {
	runs := &fakeRuns{runResp: daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "r99"}}}
	env := &ToolEnvironment{Runs: runs, ProjectPath: "/abs/project"}
	tool := findTool(t, BuildTools(env), "agentflow.run_workflow")
	input := json.RawMessage(`{"workflow_ref":"build","inputs":{"name":"x"}}`)
	result, err := tool.Invoke(context.Background(), input)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if runs.runReq.WorkflowRef != "build" {
		t.Fatalf("workflow_ref: %q", runs.runReq.WorkflowRef)
	}
	if runs.runReq.WorkingDir != "/abs/project" {
		t.Fatalf("working_dir: %q", runs.runReq.WorkingDir)
	}
	if runs.runReq.Inputs["name"] != "x" {
		t.Fatalf("inputs: %+v", runs.runReq.Inputs)
	}
	if result.(runWorkflowOutput).Run.ID != "r99" {
		t.Fatalf("unexpected run id")
	}
}

func TestRunWorkflowRejectsMissingRequiredInputsWhenDefinitionAvailable(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "workflows"), 0o755); err != nil {
		t.Fatalf("mkdir workflows: %v", err)
	}
	spec := []byte("version: \"1\"\nname: feat-v2\ndescription: local feat\ninputs:\n  feature:\n    type: string\n    required: true\nnodes:\n  - id: start\n    kind: noop\n")
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "workflows", "feat-v2.yaml"), spec, 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}

	runs := &fakeRuns{}
	tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs, ProjectPath: dir}), "agentflow.run_workflow")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"feat-v2"}`))
	if err == nil || !strings.Contains(err.Error(), `input "feature" is required`) {
		t.Fatalf("expected required input error, got %v", err)
	}
	if runs.runReq.WorkflowRef != "" {
		t.Fatalf("run should not have been queued: %+v", runs.runReq)
	}
}

func TestRunWorkflowRequiresRef(t *testing.T) {
	tool := findTool(t, BuildTools(&ToolEnvironment{Runs: &fakeRuns{}}), "agentflow.run_workflow")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "workflow_ref is required") {
		t.Fatalf("expected workflow_ref error, got %v", err)
	}
}

func TestInspectWorkflowAggregatesIncludes(t *testing.T) {
	runs := &fakeRuns{
		inspectResp:   daemon.WorkflowInspectResponse{RunID: "r1", Workflow: "build"},
		timelineResp:  daemon.WorkflowTimelineResponse{RunID: "r1"},
		nodesResp:     daemon.WorkflowNodesResponse{RunID: "r1"},
		summaryResp:   daemon.WorkflowSummaryResponse{RunID: "r1"},
		artifactsResp: daemon.WorkflowArtifactsResponse{RunID: "r1"},
	}
	tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
	input := json.RawMessage(`{"run_id":"r1","include_timeline":true,"include_nodes":true,"include_summary":true,"include_artifacts":true}`)
	result, err := tool.Invoke(context.Background(), input)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(inspectWorkflowOutput)
	if out.Inspect.RunID != "r1" || out.Timeline == nil || out.Nodes == nil || out.Summary == nil || out.Artifacts == nil {
		t.Fatalf("missing aggregated parts: %+v", out)
	}
}

func TestInspectWorkflowIgnoresMissingSummary(t *testing.T) {
	runs := &fakeRuns{
		inspectResp: daemon.WorkflowInspectResponse{RunID: "r1", Workflow: "build"},
		summaryErr:  os.ErrNotExist,
	}
	tool := findTool(t, BuildTools(&ToolEnvironment{Runs: runs}), "agentflow.inspect_workflow")
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"run_id":"r1","include_summary":true}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	out := result.(inspectWorkflowOutput)
	if out.Summary != nil {
		t.Fatalf("expected summary to be omitted when missing, got %+v", out.Summary)
	}
}

func TestReadProjectListReadSearch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// hello world\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "runs"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "runs", "secret"), []byte("nope"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}

	env := &ToolEnvironment{ProjectReader: NewProjectReader(dir)}
	tool := findTool(t, BuildTools(env), "agentflow.read_project")

	listResult, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"list"}`))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	list := listResult.(readProjectOutput)
	for _, e := range list.Entries {
		if strings.Contains(e.Path, ".agentflow/runs") {
			t.Fatalf("denied path returned: %s", e.Path)
		}
	}

	readResult, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"read","path":"main.go"}`))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(readResult.(readProjectOutput).File.Content, "hello world") {
		t.Fatalf("file content missing hello world")
	}

	searchResult, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"search","path":"","query":"hello"}`))
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(searchResult.(readProjectOutput).Matches) == 0 {
		t.Fatalf("expected search matches")
	}
}

func TestReadProjectRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	env := &ToolEnvironment{ProjectReader: NewProjectReader(dir)}
	tool := findTool(t, BuildTools(env), "agentflow.read_project")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"read","path":"../../etc/passwd"}`))
	if err == nil {
		t.Fatal("expected error for traversal")
	}
}

func TestReadProjectDeniesAgentflowRuns(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".agentflow", "runs"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agentflow", "runs", "data"), []byte("secret"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	env := &ToolEnvironment{ProjectReader: NewProjectReader(dir)}
	tool := findTool(t, BuildTools(env), "agentflow.read_project")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"operation":"read","path":".agentflow/runs/data"}`))
	if !errors.Is(err, ErrPathDenied) {
		t.Fatalf("expected ErrPathDenied, got %v", err)
	}
}

func TestAskEnvironmentSendsReadOnlySandboxAndWorkingDir(t *testing.T) {
	provider := &fakeProvider{result: ports.AgentResult{Text: "answer"}}
	registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": provider})
	env := &ToolEnvironment{
		Providers:        registry,
		EnabledProviders: []string{"codex"},
		ProjectPath:      "/abs/project",
	}
	tool := findTool(t, BuildTools(env), "agentflow.ask_environment")
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"what is this"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if result.(askEnvironmentOutput).Text != "answer" {
		t.Fatalf("unexpected text")
	}
	if provider.received.WorkingDir != "/abs/project" {
		t.Fatalf("working_dir: %q", provider.received.WorkingDir)
	}
	if provider.received.Sandbox != (workflow.SandboxSpec{Mode: "read-only"}) {
		t.Fatalf("sandbox not read-only: %+v", provider.received.Sandbox)
	}
}

func TestAskEnvironmentRejectsDisabledProvider(t *testing.T) {
	provider := &fakeProvider{}
	registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{"codex": provider, "claude": provider})
	env := &ToolEnvironment{
		Providers:        registry,
		EnabledProviders: []string{"codex"},
	}
	tool := findTool(t, BuildTools(env), "agentflow.ask_environment")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"claude","prompt":"hi"}`))
	if err == nil || !strings.Contains(err.Error(), "is not enabled") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

func TestAskEnvironmentRejectsUnknownProvider(t *testing.T) {
	registry := ports.NewStaticAgentProviderRegistry(map[string]ports.AgentProvider{})
	env := &ToolEnvironment{Providers: registry}
	tool := findTool(t, BuildTools(env), "agentflow.ask_environment")
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"provider":"codex","prompt":"hi"}`))
	if err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("expected not-registered error, got %v", err)
	}
}

func TestWithRecorderRecordsSuccessAndFailure(t *testing.T) {
	rec := &fakeRecorder{}
	env := &ToolEnvironment{
		Runs:     &fakeRuns{runErr: errors.New("boom")},
		Recorder: rec,
	}
	tool := WithRecorder(env, findTool(t, BuildTools(env), "agentflow.run_workflow"))
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"x"}`))
	if err == nil {
		t.Fatal("expected boom")
	}
	if len(rec.calls) != 1 || rec.calls[0].status != ToolCallFailed {
		t.Fatalf("expected one failed call, got %+v", rec.calls)
	}

	rec2 := &fakeRecorder{}
	env2 := &ToolEnvironment{
		Runs:     &fakeRuns{runResp: daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "ok"}}},
		Recorder: rec2,
	}
	tool2 := WithRecorder(env2, findTool(t, BuildTools(env2), "agentflow.run_workflow"))
	_, err = tool2.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"y"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rec2.calls) != 1 || rec2.calls[0].status != ToolCallSucceeded {
		t.Fatalf("expected one succeeded call, got %+v", rec2.calls)
	}
}
