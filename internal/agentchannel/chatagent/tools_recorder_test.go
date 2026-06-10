package chatagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/daemon"
)

type finishErrorRecorder struct {
	startedName string
	startedReq  any
	finishErr   error
	lastStatus  ToolCallStatus
}

func (r *finishErrorRecorder) Start(_ context.Context, name string, request any) (string, error) {
	r.startedName = name
	r.startedReq = request
	return "tool-1", nil
}

func (r *finishErrorRecorder) Finish(_ context.Context, _ string, status ToolCallStatus, _ any, _ string) error {
	r.lastStatus = status
	return r.finishErr
}

func TestShouldIgnoreRecorderFinishErrorsWhenToolSucceeds(t *testing.T) {
	rec := &finishErrorRecorder{finishErr: errors.New("finish boom")}
	env := &ToolEnvironment{
		Projects: &fakeProjects{projects: []app.Project{{Name: "demo"}}},
		Recorder: rec,
	}

	tool := WithRecorder(env, findTool(t, BuildTools(env), "agentflow.list_projects"))
	result, err := tool.Invoke(context.Background(), json.RawMessage(`null`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}

	out, ok := result.(listProjectsOutput)
	if !ok || len(out.Projects) != 1 || out.Projects[0].Name != "demo" {
		t.Fatalf("unexpected result: %#v", result)
	}
	if rec.startedName != "agentflow.list_projects" {
		t.Fatalf("unexpected tool name recorded: %q", rec.startedName)
	}
	if raw, ok := rec.startedReq.(json.RawMessage); !ok || string(raw) != "null" {
		t.Fatalf("unexpected request recorded: %#v", rec.startedReq)
	}
	if rec.lastStatus != ToolCallSucceeded {
		t.Fatalf("expected succeeded status, got %q", rec.lastStatus)
	}
}

func TestShouldIgnoreRecorderFinishErrorsWhenToolFails(t *testing.T) {
	rec := &finishErrorRecorder{finishErr: errors.New("finish boom")}
	env := &ToolEnvironment{
		Runs:     &fakeRuns{runErr: errors.New("backend boom")},
		Recorder: rec,
	}

	tool := WithRecorder(env, findTool(t, BuildTools(env), "agentflow.run_workflow"))
	_, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow_ref":"demo"}`))
	if err == nil || !strings.Contains(err.Error(), "run workflow demo: backend boom") {
		t.Fatalf("expected wrapped backend error, got %v", err)
	}

	if rec.startedName != "agentflow.run_workflow" {
		t.Fatalf("unexpected tool name recorded: %q", rec.startedName)
	}
	if raw, ok := rec.startedReq.(json.RawMessage); !ok || string(raw) != `{"workflow_ref":"demo"}` {
		t.Fatalf("unexpected request recorded: %#v", rec.startedReq)
	}
	if rec.lastStatus != ToolCallFailed {
		t.Fatalf("expected failed status, got %q", rec.lastStatus)
	}
}

func TestShouldUseDaemonDefinitionWhenRecorderWrapsTool(t *testing.T) {
	rec := &finishErrorRecorder{}
	defs := &fakeDefinitions{def: daemon.WorkflowDefinitionResponse{WorkflowDefinition: daemon.WorkflowDefinition{ID: "wf-1"}}}
	env := &ToolEnvironment{
		Definitions: defs,
		Recorder:    rec,
	}

	tool := WithRecorder(env, findTool(t, BuildTools(env), "agentflow.describe_workflow"))
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"workflow":"wf-1"}`))
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}

	if _, ok := result.(describeWorkflowOutput); !ok {
		t.Fatalf("unexpected result type: %T", result)
	}
	if rec.lastStatus != ToolCallSucceeded {
		t.Fatalf("expected succeeded status, got %q", rec.lastStatus)
	}
}
