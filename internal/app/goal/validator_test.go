package goal

import (
	"strings"
	"testing"

	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestValidatorAcceptsValidSpec(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "bash", Command: "echo hi"},
			{ID: "b", Kind: "agent", Provider: "codex", Prompt: "do a thing", DependsOn: []string{"a"}},
		},
	}
	v := &Validator{}
	report, err := v.Validate(spec)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if report != "" {
		t.Errorf("expected empty report, got %q", report)
	}
}

func TestValidatorRejectsAgentWithoutPrompt(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "agent", Provider: "codex", Prompt: ""},
		},
	}
	v := &Validator{}
	report, err := v.Validate(spec)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !strings.Contains(report, "agent kind requires a non-empty prompt") {
		t.Errorf("expected prompt error, got %q", report)
	}
}

func TestValidatorRejectsBashWithoutCommand(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "bash", Command: ""},
		},
	}
	v := &Validator{}
	report, err := v.Validate(spec)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !strings.Contains(report, "bash kind requires a non-empty command") {
		t.Errorf("expected command error, got %q", report)
	}
}

func TestValidatorDetectsDuplicateNodeIDs(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "bash", Command: "echo 1"},
			{ID: "a", Kind: "bash", Command: "echo 2"},
		},
	}
	v := &Validator{}
	report, err := v.Validate(spec)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !strings.Contains(report, "duplicate node id") {
		t.Errorf("expected duplicate-id error, got %q", report)
	}
}

func TestValidatorRejectsCycle(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "noop", DependsOn: []string{"b"}},
			{ID: "b", Kind: "noop", DependsOn: []string{"a"}},
		},
	}
	v := &Validator{}
	report, err := v.Validate(spec)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !strings.Contains(report, "plan:") {
		t.Errorf("expected plan error, got %q", report)
	}
}
