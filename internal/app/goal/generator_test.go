package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestGeneratorSucceedsOnFirstAttempt(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"sample","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`},
	)
	g := &Generator{Provider: prov, MaxRetries: 3, Validator: &Validator{}}
	spec, attempts, err := g.Generate(ctx, `{"title":"x"}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if spec == nil {
		t.Fatal("spec is nil")
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	if spec.Name != "sample" {
		t.Errorf("Name = %q, want sample", spec.Name)
	}
}

func TestGeneratorRetriesOnValidationFailure(t *testing.T) {
	ctx := context.Background()
	// First call returns invalid spec (no command), second
	// returns a valid one.
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`}, // missing command
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash","command":"echo fixed"}]}`},
	)
	g := &Generator{Provider: prov, MaxRetries: 3, Validator: &Validator{}}
	spec, attempts, err := g.Generate(ctx, `{"title":"x"}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2 (1 failure + 1 success)", attempts)
	}
	if spec.Nodes[0].Command != "echo fixed" {
		t.Errorf("Command = %q, want echo fixed", spec.Nodes[0].Command)
	}
}

func TestGeneratorExhaustsRetries(t *testing.T) {
	ctx := context.Background()
	// Three invalid responses, MaxRetries=2 → total 3 attempts,
	// then error.
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`},
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`},
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`},
	)
	g := &Generator{Provider: prov, MaxRetries: 2, Validator: &Validator{}}
	_, attempts, err := g.Generate(ctx, `{}`)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed validation") {
		t.Errorf("error = %v, want failed validation", err)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
}

func TestGeneratorExtractsFencedJSON(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "Here is the spec:\n```json\n{\"name\":\"x\",\"nodes\":[{\"id\":\"a\",\"kind\":\"bash\",\"command\":\"echo hi\"}]}\n```\nDone."},
	)
	g := &Generator{Provider: prov, MaxRetries: 0, Validator: &Validator{}}
	spec, _, err := g.Generate(ctx, `{}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if spec.Name != "x" {
		t.Errorf("Name = %q, want x", spec.Name)
	}
}

func TestGeneratorRejectsNilProvider(t *testing.T) {
	g := &Generator{}
	_, _, err := g.Generate(context.Background(), `{}`)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestGeneratorFallsBackToBareNodesWrapper(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","description":"d","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`},
	)
	g := &Generator{Provider: prov, MaxRetries: 0, Validator: &Validator{}}
	spec, _, err := g.Generate(ctx, `{}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if spec.Version != "1" {
		t.Errorf("Version = %q, want 1", spec.Version)
	}
}

// TestGeneratorRetriesIndefinitelyWhenMaxRetriesNegative is a
// regression test for the "negative --max-generate-retries
// aborts immediately" bug. When callers set MaxRetries < 0 to
// disable the retry cap (as documented on the struct and the CLI
// flag), the loop must run at least once and keep retrying until
// the validator accepts the spec.
func TestGeneratorRetriesIndefinitelyWhenMaxRetriesNegative(t *testing.T) {
	ctx := context.Background()
	// Two invalid specs (no command) followed by a valid one.
	// With MaxRetries = -1 the loop should run past the
	// would-be cap of 0 and succeed on attempt 3.
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`},
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`},
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash","command":"echo fixed"}]}`},
	)
	g := &Generator{Provider: prov, MaxRetries: -1, Validator: &Validator{}}
	spec, attempts, err := g.Generate(ctx, `{}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if attempts != 3 {
		t.Errorf("attempts = %d, want 3 (negative cap must not abort early)", attempts)
	}
	if spec == nil || len(spec.Nodes) == 0 {
		t.Fatal("spec is nil or empty")
	}
	if spec.Nodes[0].Command != "echo fixed" {
		t.Errorf("Command = %q, want echo fixed", spec.Nodes[0].Command)
	}
}

// TestGeneratorStripsV2FieldsFromV1Spec is a regression test
// for the v1 "imports are not supported" launch failure. The
// LLM frequently emits `"imports": null` (which the in-memory
// validator accepts because the Go field unmarshals to nil),
// but the YAML marshaller without `omitempty` would write
// `imports: []` and the YAML loader would re-introduce a
// non-nil empty slice, tripping the use-case validator. The
// generator now strips the v2-only fields defensively before
// validation, so the spec the launcher hands to the use case
// never carries them on a v1 spec.
func TestGeneratorStripsV2FieldsFromV1Spec(t *testing.T) {
	ctx := context.Background()
	// LLM emits a v1 spec with `"imports": null` (passes
	// the in-memory validator because the field is nil) and
	// explicit empty `outputs` / `hooks` / `steps` arrays
	// (which the validator would catch). The strip helper
	// must clear all four so the validator accepts the spec
	// and the launcher hands a clean v1 to the use case.
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: `{"version":"1","name":"x","nodes":[{"id":"a","kind":"bash","command":"echo"}],"imports":null,"outputs":null,"hooks":null,"steps":null}`},
	)
	g := &Generator{Provider: prov, MaxRetries: 0, Validator: &Validator{}}
	spec, _, err := g.Generate(ctx, `{}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if spec == nil {
		t.Fatal("spec is nil")
	}
	if spec.Imports != nil {
		t.Errorf("Imports = %#v, want nil (strip helper must clear v2 fields on v1)", spec.Imports)
	}
	if spec.Outputs != nil {
		t.Errorf("Outputs = %#v, want nil", spec.Outputs)
	}
	if spec.Hooks != nil {
		t.Errorf("Hooks = %#v, want nil", spec.Hooks)
	}
	if spec.Steps != nil {
		t.Errorf("Steps = %#v, want nil", spec.Steps)
	}
}

// TestStripV2FieldsForV1OnlyTouchesV1 pins the strip helper's
// version gating: v2 specs must keep their v2 fields intact so
// the loader can resolve imports and the runtime can use
// outputs/hooks/steps.
func TestStripV2FieldsForV1OnlyTouchesV1(t *testing.T) {
	t.Run("v1 clears", func(t *testing.T) {
		spec := &coreworkflow.WorkflowSpec{
			Version: coreworkflow.WorkflowVersion1,
			Name:    "v1",
			Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: coreworkflow.NodeKindBash, Command: "echo"}},
			Imports: []coreworkflow.ImportSpec{{Path: "x.yaml"}},
			Outputs: map[string]coreworkflow.OutputSpec{"r": {}},
			Hooks:   []coreworkflow.HookSpec{{Phase: "before_run", Kind: "bash"}},
			Steps:   map[string]coreworkflow.ReusableStepSpec{"s": {}},
		}
		stripV2FieldsForV1(spec)
		if spec.Imports != nil || spec.Outputs != nil || spec.Hooks != nil || spec.Steps != nil {
			t.Errorf("expected v2 fields cleared on v1, got Imports=%#v Outputs=%#v Hooks=%#v Steps=%#v",
				spec.Imports, spec.Outputs, spec.Hooks, spec.Steps)
		}
	})
	t.Run("v2 keeps", func(t *testing.T) {
		spec := &coreworkflow.WorkflowSpec{
			Version: coreworkflow.WorkflowVersion2,
			Name:    "v2",
			Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: coreworkflow.NodeKindBash, Command: "echo"}},
			Imports: []coreworkflow.ImportSpec{{Path: "x.yaml"}},
		}
		stripV2FieldsForV1(spec)
		if len(spec.Imports) != 1 {
			t.Errorf("expected v2 Imports preserved, got %#v", spec.Imports)
		}
	})
}

// TestStripV2FieldsForV1ClearsNodeLevelV2Fields is a regression
// test for the "node params are not supported in workflow version
// \"1\"" launch failure. The LLM emits a v1 spec with v2-only
// fields on every node (ref, params, outputs). The strip helper
// must clear them on every node, recursively, so the in-memory
// validator accepts the spec and the YAML roundtrip does not
// reintroduce them as non-nil empty maps.
//
// The companion yaml tag fix in spec.go (adding `,omitempty` to
// the NodeSpec v2 fields) is the primary defense; this is the
// backstop the generator's defense-in-depth relies on.
func TestStripV2FieldsForV1ClearsNodeLevelV2Fields(t *testing.T) {
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "v1",
		Nodes: []coreworkflow.NodeSpec{
			{
				ID:     "parent",
				Kind:   coreworkflow.NodeKindBash,
				Ref:    "should-be-cleared",
				Params: map[string]any{"model": "x"},
				Outputs: map[string]coreworkflow.NodeOutputSpec{
					"r": {},
				},
				Nodes: []coreworkflow.NodeSpec{
					{
						ID:     "child",
						Kind:   coreworkflow.NodeKindAgent,
						Ref:    "also-cleared",
						Params: map[string]any{"k": "v"},
					},
				},
			},
		},
	}
	stripV2FieldsForV1(spec)
	if spec.Nodes[0].Ref != "" {
		t.Errorf("parent.Ref = %q, want empty", spec.Nodes[0].Ref)
	}
	if spec.Nodes[0].Params != nil {
		t.Errorf("parent.Params = %#v, want nil", spec.Nodes[0].Params)
	}
	if spec.Nodes[0].Outputs != nil {
		t.Errorf("parent.Outputs = %#v, want nil", spec.Nodes[0].Outputs)
	}
	if got := spec.Nodes[0].Nodes[0].Ref; got != "" {
		t.Errorf("child.Ref = %q, want empty (must recurse)", got)
	}
	if spec.Nodes[0].Nodes[0].Params != nil {
		t.Errorf("child.Params = %#v, want nil (must recurse)", spec.Nodes[0].Nodes[0].Params)
	}
}
