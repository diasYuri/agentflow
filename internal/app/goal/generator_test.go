package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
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
