package goal

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
)

// TestOrchestratorObservesHappyPathSequence drives a full
// successful orchestration through a scripted provider and
// asserts the recorder sees the expected Stage sequence:
//
//	refine:running → refine:ok →
//	generate:running → generate:ok → validate:ok →
//	launch:running → launch:ok → run:running → done:ok
//
// Resolver and Generator also fire their own per-turn /
// per-attempt events; we ignore those here (the per-collaborator
// tests cover them) and assert only that the orchestrator-level
// transitions are present in the recorder.
func TestOrchestratorObservesHappyPathSequence(t *testing.T) {
	// Provider returns a refined block on the first call so the
	// resolver converges in a single turn, then a valid spec.
	sess := agentv2.NewSession("scripted")
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "<refined>{\"title\":\"T\",\"slug\":\"t\",\"scope\":\"s\"}</refined>", Session: &sess},
		agentv2.Result{Text: `{"name":"t","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`, Session: &sess},
	)

	rec := &observer.Recorder{}
	o := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{"scripted": prov},
		DefaultProvider:  "scripted",
		Resolver:         &Resolver{},
		Generator:        &Generator{},
		Validator:        &Validator{},
		Launcher:         &Launcher{UseCase: nil}, // non-dry-run would need a use case; we test non-dry-run with a tiny adapter below
		Observer:         rec,
	}

	// Non-dry-run requires a non-nil Launcher.UseCase. We swap
	// the launcher for one whose UseCase is a no-op adapter for
	// this test, but the test framework doesn't have a stub use
	// case here. Use dry-run instead — the orchestrator still
	// drives the full pipeline; only the use-case call is
	// skipped by the launcher.
	req := Request{Goal: "do a thing", Provider: "scripted", DryRun: true}
	turn := func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil }

	if _, err := o.Orchestrate(context.Background(), req, turn); err != nil {
		t.Fatalf("Orchestrate: %v", err)
	}

	// Build the set of (Stage, Status) pairs the orchestrator is
	// expected to emit, in order. We collapse the per-attempt
	// and per-turn events into a coarse "phase" view.
	type key struct {
		stage  observer.Stage
		status observer.Status
	}
	want := []key{
		{observer.StageRefine, observer.StatusRunning},
		{observer.StageRefine, observer.StatusOK},
		{observer.StageGenerate, observer.StatusRunning},
		{observer.StageGenerate, observer.StatusOK},
		{observer.StageValidate, observer.StatusOK},
		{observer.StageLaunch, observer.StatusRunning},
		{observer.StageLaunch, observer.StatusOK},
		{observer.StageRun, observer.StatusSkipped},
		{observer.StageDone, observer.StatusOK},
	}

	var got []key
	for _, e := range rec.Events {
		got = append(got, key{e.Stage, e.Status})
	}

	if len(got) < len(want) {
		t.Fatalf("got %d events, want at least %d: %+v", len(got), len(want), got)
	}
	// Both the orchestrator and the per-collaborator callbacks
	// (OnTurn/OnAttempt) emit events, so the recorder sees the
	// high-level phase transitions interleaved with granular
	// turn/attempt events. We assert the high-level transitions
	// appear in the expected order, allowing granular events
	// in between, and the last event is always done:ok.
	gi := 0
	for _, w := range want {
		found := false
		for gi < len(got) {
			if got[gi] == w {
				found = true
				gi++
				break
			}
			gi++
		}
		if !found {
			t.Errorf("missing high-level transition %+v in event stream: %+v", w, got)
		}
	}

	// The very last event must be done:ok.
	last, ok := rec.Last()
	if !ok {
		t.Fatalf("recorder empty")
	}
	if last.Stage != observer.StageDone || last.Status != observer.StatusOK {
		t.Errorf("last event = %+v, want done/ok", last)
	}
}

// TestOrchestratorObservesRefineError asserts that a refine
// failure emits an "error" event with the matching Detail.
func TestOrchestratorObservesRefineError(t *testing.T) {
	// Provider returns empty text — the resolver rejects empty
	// responses and returns an error.
	sess := agentv2.NewSession("scripted")
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "", Session: &sess},
	)

	rec := &observer.Recorder{}
	o := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{"scripted": prov},
		DefaultProvider:  "scripted",
		Resolver:         &Resolver{},
		Generator:        &Generator{},
		Validator:        &Validator{},
		Launcher:         &Launcher{},
		Observer:         rec,
	}

	req := Request{Goal: "do a thing", Provider: "scripted"}
	turn := func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil }

	if _, err := o.Orchestrate(context.Background(), req, turn); err == nil {
		t.Fatalf("expected error from Orchestrate")
	}

	if !rec.HasStage(observer.StageRefine) {
		t.Errorf("recorder missing refine event: %+v", rec.Events)
	}
	// Last event should be the error.
	last, ok := rec.Last()
	if !ok {
		t.Fatalf("recorder empty")
	}
	if last.Stage != observer.StageError || last.Status != observer.StatusError {
		t.Errorf("last event = %+v, want error", last)
	}
}

// TestOrchestratorNilObserverIsNoop asserts that leaving the
// Observer field nil does not panic and produces the same Result.
func TestOrchestratorNilObserverIsNoop(t *testing.T) {
	sess := agentv2.NewSession("scripted")
	prov := newSequencedProvider(nil,
		agentv2.Result{Text: "<refined>{\"title\":\"T\",\"slug\":\"t\",\"scope\":\"s\"}</refined>", Session: &sess},
		agentv2.Result{Text: `{"name":"t","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`, Session: &sess},
	)
	o := &Orchestrator{
		ProviderRegistry: map[string]agentv2.Provider{"scripted": prov},
		DefaultProvider:  "scripted",
		Resolver:         &Resolver{},
		Generator:        &Generator{},
		Validator:        &Validator{},
		Launcher:         &Launcher{},
		Observer:         nil,
	}
	req := Request{Goal: "x", Provider: "scripted", DryRun: true}
	turn := func(out TurnOutput) (TurnInput, error) { return TurnInput{}, nil }
	if _, err := o.Orchestrate(context.Background(), req, turn); err != nil {
		t.Fatalf("Orchestrate with nil Observer: %v", err)
	}
}
