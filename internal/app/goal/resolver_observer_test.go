package goal

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

// TestResolverOnTurnFiresAtThreePoints asserts that the OnTurn
// callback fires at "ask" (before turn callback), "reply" (after
// turn callback), and "converged" (when parseRefinedBlock matches)
// during a happy-path refinement.
func TestResolverOnTurnFiresAtThreePoints(t *testing.T) {
	// Provider returns a question on turn 1, then a refined block
	// on turn 2 (resumed with the user's reply).
	sess := agentv2.NewSession("scripted")
	p := newSequencedProvider(nil,
		agentv2.Result{Text: "Which language should I target?", Session: &sess},
		agentv2.Result{Text: "<refined>{\"title\":\"T\",\"slug\":\"t\",\"scope\":\"s\"}</refined>", Session: &sess},
	)
	r := &Resolver{Provider: p, MaxRounds: 5}

	type call struct {
		turn        int
		kind, text  string
	}
	var calls []call
	r.OnTurn = func(turn int, kind, text string) {
		calls = append(calls, call{turn, kind, text})
	}

	// User replies "Go" to the question on turn 1; the resolver
	// should converge on turn 2 and skip the user prompt.
	turn := func(out TurnOutput) (TurnInput, error) {
		if out.NeedsUserInput {
			return TurnInput{UserMessage: "Go"}, nil
		}
		return TurnInput{UserMessage: ""}, nil
	}

	summary, turns, err := r.Refine(context.Background(), "do a thing", nil, turn)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if summary == nil || turns != 2 {
		t.Fatalf("got summary=%v turns=%d, want non-nil + 2", summary, turns)
	}

	want := []call{
		{1, "ask", "Which language should I target?"},
		{1, "reply", "Go"},
		{2, "converged", ""},
	}
	if len(calls) != len(want) {
		t.Fatalf("got %d OnTurn calls, want %d: %+v", len(calls), len(want), calls)
	}
	for i, w := range want {
		if calls[i] != w {
			t.Errorf("calls[%d] = %+v, want %+v", i, calls[i], w)
		}
	}
}

// TestResolverOnTurnNilIsNoop asserts that a nil OnTurn is safe.
func TestResolverOnTurnNilIsNoop(t *testing.T) {
	sess := agentv2.NewSession("scripted")
	p := newSequencedProvider(nil,
		agentv2.Result{Text: "<refined>{\"title\":\"T\",\"slug\":\"t\",\"scope\":\"s\"}</refined>", Session: &sess},
	)
	r := &Resolver{Provider: p, MaxRounds: 5}
	turn := func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil }
	if _, _, err := r.Refine(context.Background(), "x", nil, turn); err != nil {
		t.Fatalf("Refine with nil OnTurn: %v", err)
	}
}

// Sanity: keep corerun import alive even if a test is stripped.
var _ = corerun.SourceGoal
