package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
)

func TestResolverConvergesOnFirstTurn(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "Got it.\n\n<refined>\n{\"title\":\"fix-bug\",\"slug\":\"fix-bug\",\"scope\":\"x\"}\n</refined>\n\nReady."},
	)
	r := &Resolver{Provider: prov, MaxRounds: 5}
	calls := 0
	turn := func(out TurnOutput) (TurnInput, error) {
		calls++
		return TurnInput{Done: true}, nil
	}
	refined, turns, err := r.Refine(ctx, "fix the bug", nil, turn)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if refined == nil {
		t.Fatal("refined is nil")
	}
	if refined.Title != "fix-bug" {
		t.Errorf("Title = %q, want fix-bug", refined.Title)
	}
	if turns != 1 {
		t.Errorf("turns = %d, want 1", turns)
	}
	if calls != 0 {
		t.Errorf("turn callback called %d times, want 0 (refined on first turn)", calls)
	}
}

func TestResolverHandlesMultiTurnQuestion(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		// Turn 1: a question
		agentv2.Result{Text: "Which file should I look at?"},
		// Turn 2: user replied, ask another question
		agentv2.Result{Text: "Got it. Any constraints?"},
		// Turn 3: refined block
		agentv2.Result{Text: "<refined>\n{\"title\":\"x\",\"slug\":\"x\"}\n</refined>"},
	)
	r := &Resolver{Provider: prov, MaxRounds: 5}
	turnCalls := 0
	turn := func(out TurnOutput) (TurnInput, error) {
		turnCalls++
		if !out.NeedsUserInput {
			t.Errorf("turn %d: NeedsUserInput = false, want true", turnCalls)
		}
		return TurnInput{UserMessage: "see foo.go"}, nil
	}
	refined, turns, err := r.Refine(ctx, "fix the bug", nil, turn)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if refined == nil {
		t.Fatal("refined is nil")
	}
	if turns != 3 {
		t.Errorf("turns = %d, want 3", turns)
	}
	if turnCalls != 2 {
		t.Errorf("turn callback called %d times, want 2 (questions on turns 1 and 2)", turnCalls)
	}
}

// recordingProvider wraps a scripted provider and records every
// Request it received. Used by the regression test below to assert
// that the resolver sets a non-empty Prompt on resumed turns
// (defensive fix for the v1-only / strict-validator case).
type recordingProvider struct {
	*scriptedProvider
	captured []agentv2.Request
}

func (p *recordingProvider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	p.captured = append(p.captured, req)
	return p.scriptedProvider.RunV2(ctx, req, sink)
}

// TestResolverSetsPromptOnResumedTurns is a regression test for
// the "validation_failed: prompt is required" bug that surfaced
// during real usage. The resolver must set both Prompt and
// ContinuePrompt on continued turns so that v1-style providers
// and strict validators (e.g. pi v2 prior to the fix) work.
func TestResolverSetsPromptOnResumedTurns(t *testing.T) {
	ctx := context.Background()
	inner := newSequencedProvider(nil,
		agentv2.Result{Text: "What file?"},                     // turn 1: question
		agentv2.Result{Text: "<refined>\n{\"title\":\"x\"}\n</refined>"}, // turn 2: refined
	)
	prov := &recordingProvider{scriptedProvider: inner}

	r := &Resolver{Provider: prov, MaxRounds: 5}
	turn := func(out TurnOutput) (TurnInput, error) {
		return TurnInput{UserMessage: "see foo.go"}, nil
	}
	if _, _, err := r.Refine(ctx, "fix the bug", nil, turn); err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if len(prov.captured) != 2 {
		t.Fatalf("expected 2 provider calls, got %d", len(prov.captured))
	}
	// Turn 1: first call, session nil, Prompt must be non-empty.
	if strings.TrimSpace(prov.captured[0].Prompt) == "" {
		t.Errorf("turn 1: Prompt is empty")
	}
	if prov.captured[0].ContinuePrompt != "" {
		t.Errorf("turn 1: ContinuePrompt = %q, want empty", prov.captured[0].ContinuePrompt)
	}
	// Turn 2: resumed session, both Prompt and ContinuePrompt
	// must be non-empty (the user reply).
	if strings.TrimSpace(prov.captured[1].Prompt) == "" {
		t.Errorf("turn 2: Prompt is empty (defensive fix should set it on resumed turns)")
	}
	if strings.TrimSpace(prov.captured[1].ContinuePrompt) == "" {
		t.Errorf("turn 2: ContinuePrompt is empty")
	}
	if prov.captured[1].Prompt != prov.captured[1].ContinuePrompt {
		t.Errorf("turn 2: Prompt (%q) and ContinuePrompt (%q) should match", prov.captured[1].Prompt, prov.captured[1].ContinuePrompt)
	}
	if prov.captured[1].Session == nil {
		t.Error("turn 2: Session is nil (should be the resumed session)")
	}
}

func TestResolverRespectsMaxRounds(t *testing.T) {
	ctx := context.Background()
	// 10 questions, never converges.
	questions := make([]agentv2.Result, 10)
	for i := range questions {
		questions[i] = agentv2.Result{Text: "What about " + string(rune('a'+i)) + "?"}
	}
	prov := newSequencedProvider(nil, questions...)
	r := &Resolver{Provider: prov, MaxRounds: 3}
	turn := func(out TurnOutput) (TurnInput, error) {
		return TurnInput{UserMessage: "answer"}, nil
	}
	_, _, err := r.Refine(ctx, "fix the bug", nil, turn)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeded max rounds") {
		t.Errorf("error = %v, want exceeded max rounds", err)
	}
}

func TestResolverHonorsUserCancel(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "What file?"},
	)
	r := &Resolver{Provider: prov, MaxRounds: 5}
	turn := func(out TurnOutput) (TurnInput, error) {
		return TurnInput{Done: true}, nil
	}
	_, _, err := r.Refine(ctx, "fix the bug", nil, turn)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "user cancelled") {
		t.Errorf("error = %v, want user cancelled", err)
	}
}

func TestResolverRejectsEmptyGoal(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil)
	r := &Resolver{Provider: prov}
	_, _, err := r.Refine(ctx, "", nil, func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestResolverFallsBackToContinueSentinelOnBlankEnter is a
// regression test for the "v2 adapter rejected the next turn
// because the user pressed Enter on a non-question response"
// bug. The resolver must substitute a "continue" sentinel in
// place of an empty user message on resumed turns so the strict
// v2 providers do not reject the request with "prompt is
// required".
func TestResolverFallsBackToContinueSentinelOnBlankEnter(t *testing.T) {
	ctx := context.Background()
	inner := newSequencedProvider(nil,
		// Turn 1: a non-question response (no trailing "?").
		agentv2.Result{Text: "Thinking out loud about the goal."},
		// Turn 2: refined block — resolver must get here.
		agentv2.Result{Text: "<refined>\n{\"title\":\"x\",\"slug\":\"x\"}\n</refined>"},
	)
	prov := &recordingProvider{scriptedProvider: inner}

	r := &Resolver{Provider: prov, MaxRounds: 5}
	turn := func(out TurnOutput) (TurnInput, error) {
		// The scripted response is a non-question; the CLI's
		// REPL would let the user press Enter to keep going,
		// which produces an empty UserMessage.
		if out.NeedsUserInput {
			t.Errorf("NeedsUserInput = true, want false (response is a status update)")
		}
		return TurnInput{UserMessage: ""}, nil
	}
	if _, _, err := r.Refine(ctx, "fix the bug", nil, turn); err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if len(prov.captured) != 2 {
		t.Fatalf("expected 2 provider calls, got %d", len(prov.captured))
	}
	// Turn 2 is the resumed session after the blank Enter. The
	// resolver must populate BOTH Prompt and ContinuePrompt
	// with the continue sentinel — the strict v2 adapters
	// reject empty prompts.
	if got := prov.captured[1].Prompt; got != continueSentinel {
		t.Errorf("turn 2: Prompt = %q, want %q (blank Enter must fall back to sentinel)", got, continueSentinel)
	}
	if got := prov.captured[1].ContinuePrompt; got != continueSentinel {
		t.Errorf("turn 2: ContinuePrompt = %q, want %q (blank Enter must fall back to sentinel)", got, continueSentinel)
	}
}

func TestResolverSlugify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Fix the bug", "fix-the-bug"},
		{"Fix The Bug!!!", "fix-the-bug"},
		{"---", "goal"},
		{"", "goal"},
		{"  spaces  ", "spaces"},
		{"multi   spaces", "multi-spaces"},
	}
	for _, c := range cases {
		if got := slugify(c.in); got != c.want {
			t.Errorf("slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestIsQuestion(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"hello?", true},
		{"hello?  ", true},
		{"hello.\n", false},
		{"<question>foo</question>", true},
		{"", false},
		{"What's up?", true},
	}
	for _, c := range cases {
		if got := isQuestion(c.in); got != c.want {
			t.Errorf("isQuestion(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}
