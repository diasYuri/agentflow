package workflow

import (
	"strings"
	"testing"
)

func TestExpandMacrosNoOpForV1(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion1,
		Nodes: []NodeSpec{
			{ID: "a", Kind: NodeKindNoop},
		},
	}
	if err := ExpandMacros(spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Nodes) != 1 || spec.Nodes[0].ID != "a" {
		t.Fatalf("unexpected nodes: %+v", spec.Nodes)
	}
}

func TestExpandMacrosSingleNodeStep(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"greet": {
				Parameters: []string{"name"},
				Nodes: []NodeSpec{
					{ID: "say", Kind: NodeKindBash, Command: "echo ${name}"},
				},
			},
		},
		Nodes: []NodeSpec{
			{ID: "hello", Ref: "greet", Params: map[string]any{"name": "world"}},
		},
	}
	if err := ExpandMacros(spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(spec.Nodes))
	}
	if spec.Nodes[0].ID != "hello" {
		t.Fatalf("expected id hello, got %q", spec.Nodes[0].ID)
	}
	if spec.Nodes[0].Command != "echo world" {
		t.Fatalf("expected command 'echo world', got %q", spec.Nodes[0].Command)
	}
}

func TestExpandMacrosMultiNodeStep(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"pipeline": {
				Parameters: []string{"target"},
				Nodes: []NodeSpec{
					{ID: "build", Kind: NodeKindBash, Command: "build ${target}"},
					{ID: "test", Kind: NodeKindBash, Command: "test ${target}", DependsOn: []string{"build"}},
				},
			},
		},
		Nodes: []NodeSpec{
			{ID: "ci", Ref: "pipeline", Params: map[string]any{"target": "app"}},
		},
	}
	if err := ExpandMacros(spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(spec.Nodes))
	}
	build, ok := nodeByID(spec.Nodes, "ci-build")
	if !ok {
		t.Fatalf("expected ci-build node")
	}
	if build.Command != "build app" {
		t.Fatalf("expected 'build app', got %q", build.Command)
	}
	test, ok := nodeByID(spec.Nodes, "ci-test")
	if !ok {
		t.Fatalf("expected ci-test node")
	}
	if test.Command != "test app" {
		t.Fatalf("expected 'test app', got %q", test.Command)
	}
	if len(test.DependsOn) != 1 || test.DependsOn[0] != "ci-build" {
		t.Fatalf("unexpected deps: %+v", test.DependsOn)
	}
}

func TestExpandMacrosAddsCallerDependenciesToStepRoots(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"deployment": {Nodes: []NodeSpec{
				{ID: "build", Kind: NodeKindNoop},
				{ID: "lint", Kind: NodeKindNoop},
				{ID: "deploy", Kind: NodeKindNoop, DependsOn: []string{"build", "external"}},
			}},
		},
		Nodes: []NodeSpec{
			{ID: "prepare", Kind: NodeKindNoop},
			{ID: "external", Kind: NodeKindNoop},
			{ID: "release", Ref: "deployment", DependsOn: []string{"prepare"}},
		},
	}
	if err := ExpandMacros(spec); err != nil {
		t.Fatal(err)
	}
	build, ok := nodeByID(spec.Nodes, "release-build")
	if !ok || !sameStrings(build.DependsOn, []string{"prepare"}) {
		t.Fatalf("build dependencies = %#v, want [prepare]", build.DependsOn)
	}
	lint, ok := nodeByID(spec.Nodes, "release-lint")
	if !ok || !sameStrings(lint.DependsOn, []string{"prepare"}) {
		t.Fatalf("lint dependencies = %#v, want [prepare]", lint.DependsOn)
	}
	deploy, ok := nodeByID(spec.Nodes, "release-deploy")
	if !ok || !sameStrings(deploy.DependsOn, []string{"release-build", "external"}) {
		t.Fatalf("deploy dependencies = %#v, want [release-build external]", deploy.DependsOn)
	}
}

func TestExpandMacrosPreservesNestedStepCallerDependencies(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"inner": {Nodes: []NodeSpec{{ID: "work", Kind: NodeKindNoop}}},
			"outer": {Nodes: []NodeSpec{{ID: "invoke", Ref: "inner"}}},
		},
		Nodes: []NodeSpec{
			{ID: "prepare", Kind: NodeKindNoop},
			{ID: "deploy", Ref: "outer", DependsOn: []string{"prepare"}},
		},
	}
	if err := ExpandMacros(spec); err != nil {
		t.Fatal(err)
	}
	work, ok := nodeByID(spec.Nodes, "deploy")
	if !ok || !sameStrings(work.DependsOn, []string{"prepare"}) {
		t.Fatalf("nested step dependencies = %#v, want [prepare]", work.DependsOn)
	}
}

func TestExpandMacrosRejectsUnsupportedStepCallerOptions(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps:   map[string]ReusableStepSpec{"step": {Nodes: []NodeSpec{{ID: "work", Kind: NodeKindNoop}}}},
		Nodes:   []NodeSpec{{ID: "call", Ref: "step", Timeout: 1}},
	}
	err := ExpandMacros(spec)
	if err == nil || !strings.Contains(err.Error(), "may only set id, ref, params, and depends_on") {
		t.Fatalf("expected unsupported caller option error, got %v", err)
	}
}

func TestExpandMacrosRequiresIDForMultiNode(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"pipeline": {
				Parameters: []string{"x"},
				Nodes: []NodeSpec{
					{ID: "a", Kind: NodeKindNoop},
					{ID: "b", Kind: NodeKindNoop, DependsOn: []string{"a"}},
				},
			},
		},
		Nodes: []NodeSpec{
			{Ref: "pipeline", Params: map[string]any{"x": "y"}},
		},
	}
	err := ExpandMacros(spec)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "must have an id") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExpandMacrosUnknownStep(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Nodes: []NodeSpec{
			{ID: "x", Ref: "missing"},
		},
	}
	err := ExpandMacros(spec)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unknown step") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExpandMacrosRecursiveStep(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"a": {
				Parameters: []string{"x"},
				Nodes: []NodeSpec{
					{ID: "n", Ref: "a", Params: map[string]any{"x": "y"}},
				},
			},
		},
		Nodes: []NodeSpec{
			{ID: "root", Ref: "a", Params: map[string]any{"x": "y"}},
		},
	}
	err := ExpandMacros(spec)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "recursive step expansion") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExpandMacrosUndeclaredParam(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"a": {
				Parameters: []string{"x"},
				Nodes: []NodeSpec{
					{ID: "n", Kind: NodeKindNoop},
				},
			},
		},
		Nodes: []NodeSpec{
			{ID: "root", Ref: "a", Params: map[string]any{"x": "y", "z": "w"}},
		},
	}
	err := ExpandMacros(spec)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "does not declare parameter") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExpandMacrosMissingParam(t *testing.T) {
	spec := &WorkflowSpec{
		Version: WorkflowVersion2,
		Steps: map[string]ReusableStepSpec{
			"a": {
				Parameters: []string{"x"},
				Nodes: []NodeSpec{
					{ID: "n", Kind: NodeKindNoop},
				},
			},
		},
		Nodes: []NodeSpec{
			{ID: "root", Ref: "a", Params: map[string]any{}},
		},
	}
	err := ExpandMacros(spec)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "requires parameter") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func nodeByID(nodes []NodeSpec, id string) (NodeSpec, bool) {
	for _, n := range nodes {
		if n.ID == id {
			return n, true
		}
	}
	return NodeSpec{}, false
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
