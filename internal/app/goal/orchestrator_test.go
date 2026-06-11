package goal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
)

// TestOrchestratorHappyPath verifies the full pipeline using
// scripted responses. The orchestrator should:
//
//  1. Send the goal to the resolver, which returns a <refined>
//     block on the first turn.
//  2. Send the refined summary to the generator, which returns
//     a valid workflow.Spec JSON.
//  3. Validate the spec — it should pass with the empty agent
//     registry we provide.
//  4. Build a Result with Spec and Refined set.
func TestOrchestratorHappyPath(t *testing.T) {
	ctx := context.Background()

	// Two scripted providers — one for the resolver's first
	// turn, one for the generator's first turn. The
	// orchestrator wires req.Provider = "goal-resolver" then
	// "goal-generator", and we use a single scripted provider
	// that advances through the responses in order.
	resolverResp := agentv2.Result{
		Text: `Got it. Let me confirm a few details.

<refined>
{
  "title": "fix-gh-42-auth-bug",
  "slug":  "fix-gh-42-auth-bug",
  "scope": "Fix the auth bug in cmd/server, with a feature flag to bypass payment.",
  "assumptions": ["Go project", "single binary"],
  "acceptance_criteria": ["all tests pass", "no regressions"]
}
</refined>

Ready to generate.`,
	}
	generatorResp := agentv2.Result{
		Text: `{"name":"fix-gh-42-auth-bug","description":"fix auth bug","nodes":[{"id":"reproduce","kind":"bash","command":"echo running tests"}]}`,
	}
	prov := newSequencedProvider(nil, resolverResp, generatorResp)

	orch := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{
			"fake": prov,
		},
		Resolver:  &Resolver{Provider: prov, MaxRounds: 5},
		Generator: &Generator{Provider: prov, MaxRetries: 3},
		Validator: &Validator{},
		Launcher: &Launcher{
			UseCase: nil,
			RunRoot: t.TempDir(),
			Now:     func() time.Time { return time.Unix(0, 0) },
		},
	}
	req := Request{
		Goal:               "fix the auth bug in cmd/server",
		Provider:           "fake",
		MaxRefineRounds:    5,
		MaxGenerateRetries: 3,
		DryRun:             true,
	}

	turn := func(out TurnOutput) (TurnInput, error) {
		// The scripted resolver returns a <refined> block on
		// the first turn, so this callback should never fire
		// in the happy path. If it does, we treat it as a
		// signal to bail.
		if out.NeedsUserInput {
			return TurnInput{Done: true}, nil
		}
		return TurnInput{UserMessage: ""}, nil
	}

	res, err := orch.Orchestrate(ctx, req, turn)
	if err != nil {
		t.Fatalf("Orchestrate: %v", err)
	}
	if res.Spec == nil {
		t.Fatal("Spec is nil")
	}
	if res.Refined == nil {
		t.Fatal("Refined is nil")
	}
	if res.Refined.Slug != "fix-gh-42-auth-bug" {
		t.Errorf("Refined.Slug = %q, want fix-gh-42-auth-bug", res.Refined.Slug)
	}
	if res.Spec.Name != "fix-gh-42-auth-bug" {
		t.Errorf("Spec.Name = %q, want fix-gh-42-auth-bug", res.Spec.Name)
	}
	if len(res.Spec.Nodes) != 1 {
		t.Errorf("Spec.Nodes len = %d, want 1", len(res.Spec.Nodes))
	}
	if res.SpecPath == "" {
		t.Error("SpecPath is empty (launcher should have written the spec even on dry-run)")
	}
	// On dry-run the launcher does not create a run record,
	// so RunID/RunDir are empty. The CLI distinguishes dry-run
	// from a real launch by `res.RunID == ""` and suppresses
	// the "started" message accordingly.
	if res.RunID != "" {
		t.Errorf("RunID = %q, want empty on dry-run", res.RunID)
	}
	if res.RunDir != "" {
		t.Errorf("RunDir = %q, want empty on dry-run", res.RunDir)
	}
	if !strings.HasSuffix(res.SpecPath, "workflow.yaml") {
		t.Errorf("SpecPath = %q, want suffix workflow.yaml", res.SpecPath)
	}
}

func TestOrchestratorRejectsEmptyGoal(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil)
	orch := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{"fake": prov},
		Resolver:         &Resolver{Provider: prov},
		Generator:        &Generator{Provider: prov},
		Validator:        &Validator{},
		Launcher:         &Launcher{UseCase: nil},
	}
	_, err := orch.Orchestrate(ctx, Request{Provider: "fake"}, func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestOrchestratorRejectsUnknownProvider(t *testing.T) {
	ctx := context.Background()
	orch := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{},
		Resolver:         &Resolver{},
		Generator:        &Generator{},
		Validator:        &Validator{},
		Launcher:         &Launcher{UseCase: nil},
	}
	_, err := orch.Orchestrate(ctx, Request{Goal: "x", Provider: "missing"}, func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "unknown provider") {
		t.Errorf("error = %v, want unknown provider", err)
	}
}
