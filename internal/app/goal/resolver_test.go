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
	// MaxQuestions: 2 is needed to drive this multi-turn
	// conversation; the package default (1) is the over-asking
	// guard, but the test exercises the path where a real
	// back-and-forth is required (e.g. genuinely ambiguous
	// goal that needs 2 clarifications before converging).
	r := &Resolver{Provider: prov, MaxRounds: 5, MaxQuestions: 2}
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
		name string
		in   string
		want bool
	}{
		// Regression: short question marks at the end are still
		// treated as questions.
		{"short, trims whitespace", "hello?", true},
		{"short, trailing ws", "hello?  ", true},
		{"short, no question mark", "hello.\n", false},
		{"explicit question tag", "<question>foo</question>", true},
		{"empty", "", false},
		{"short what's up", "What's up?", true},
		// New behaviour (over-asking fix): only treat as a
		// question when the response is short. Long explanations
		// with a rhetorical "Ready to proceed?" are not
		// questions — the LLM is signalling readiness, not
		// asking the user to type.
		{
			name: "long response ending with ? is not a question",
			in:   "I will read the current files under internal/app/goal and produce a plan. The plan will refine the goal through a multi-turn conversation. Ready to proceed?",
			want: false,
		},
		{
			name: "three-sentence short response is not a question",
			in:   "First sentence here. Second sentence here. Third sentence ends with?",
			want: false,
		},
		// New behaviour: if the response contains a <refined>
		// block — even malformed — it is a convergence attempt,
		// not a question. parseRefinedBlockValue will produce
		// a corrective prompt on parse failure.
		{
			name: "refined block (valid) suppresses question",
			in:   "Here you go.\n<refined>\n{\"title\":\"x\",\"slug\":\"x\"}\n</refined>\nWant to proceed?",
			want: false,
		},
		{
			name: "refined block (malformed) suppresses question",
			in:   "I tried.\n<refined>\n{not valid json}\n</refined>\nWant me to fix?",
			want: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isQuestion(c.in); got != c.want {
				t.Errorf("isQuestion(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// TestResolverLimitsQuestions is the regression test for the
// over-asking bug: with the default cap (1), a chatty LLM that
// emits three question-shaped responses in a row should be
// allowed to ask the user ONCE, and the next two should be
// silently downgraded to "continue" prompts. The resolver
// converges when the LLM finally emits a <refined> block on
// turn 4.
func TestResolverLimitsQuestions(t *testing.T) {
	ctx := context.Background()
	refined := "<refined>\n{\"title\":\"x\",\"slug\":\"x\"}\n</refined>"
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "What file?"}, // turn 1: question → user asked
		agentv2.Result{Text: "Any constraints?"}, // turn 2: would be a question but silenced
		agentv2.Result{Text: "Which scope?"},     // turn 3: also silenced
		agentv2.Result{Text: refined},            // turn 4: converges
	)
	r := &Resolver{Provider: prov, MaxRounds: 5}

	turnCalls := 0
	userQuestions := 0
	turn := func(out TurnOutput) (TurnInput, error) {
		turnCalls++
		if out.NeedsUserInput {
			userQuestions++
		} else {
			// Silenced questions are still surfaced to
			// the callback so the TUI can render the
			// orchestrator's text in the timeline; the
			// callback is expected to NOT block on input
			// in that case. We return a sentinel
			// "continue" message so the LLM is forced
			// to converge.
			return TurnInput{UserMessage: ""}, nil
		}
		return TurnInput{UserMessage: "see foo.go"}, nil
	}
	summary, turns, err := r.Refine(ctx, "fix the bug", nil, turn)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if summary == nil || summary.Title != "x" {
		t.Fatalf("summary = %+v, want title=x", summary)
	}
	if turns != 4 {
		t.Errorf("turns = %d, want 4", turns)
	}
	// The user was asked exactly once (turn 1). Turns 2 and 3
	// were silenced — the LLM tried to ask, the resolver
	// downgraded to a continue sentinel, no second/third
	// user-visible question.
	if userQuestions != 1 {
		t.Errorf("user-visible questions = %d, want 1 (only the first question should reach the user)", userQuestions)
	}
}

// TestResolverRePromptsOnMalformedRefinedBlock is the regression
// test for the "<refined>{bad json}</refined>" bug: when the LLM
// signals convergence with a malformed block, the resolver must
// push the JSON error back as a corrective ContinuePrompt
// instead of treating the response as a regular turn (and
// potentially asking the user a question).
func TestResolverRePromptsOnMalformedRefinedBlock(t *testing.T) {
	ctx := context.Background()
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "<refined>\n{not valid json}\n</refined>"},  // turn 1: malformed
		agentv2.Result{Text: "<refined>\n{\"title\":\"x\",\"slug\":\"x\"}\n</refined>"}, // turn 2: fixed
	)
	rec := &recordingProvider{scriptedProvider: prov}
	r := &Resolver{Provider: rec, MaxRounds: 5}

	turnCalls := 0
	turn := func(out TurnOutput) (TurnInput, error) {
		turnCalls++
		// Critical: the user must NOT be asked on turn 1.
		// The LLM tried to converge; we should send a
		// corrective prompt instead.
		if out.NeedsUserInput {
			t.Errorf("turn %d: NeedsUserInput = true, want false (malformed <refined> must not become a user question)", turnCalls)
		}
		return TurnInput{UserMessage: ""}, nil
	}
	if _, _, err := r.Refine(ctx, "fix the bug", nil, turn); err != nil {
		t.Fatalf("Refine: %v", err)
	}
	if turnCalls != 0 {
		t.Errorf("turn callback called %d times, want 0 (no user-visible questions on a malformed-refined turn)", turnCalls)
	}
	// Verify the corrective prompt was sent on turn 2.
	if len(rec.captured) < 2 {
		t.Fatalf("expected 2 provider calls, got %d", len(rec.captured))
	}
	if !strings.Contains(rec.captured[1].ContinuePrompt, "invalid JSON") {
		t.Errorf("turn 2 ContinuePrompt = %q, want it to mention 'invalid JSON'", rec.captured[1].ContinuePrompt)
	}
}
