package maestro_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestObservabilityEvaluatesScorecardsRoutesAndPurges(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC)
	sequence := 0
	service, err := appmaestro.NewObservabilityService(store, func() string { sequence++; return fmt.Sprintf("id-%d", sequence) }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	for index := 0; index < 20; index++ {
		trace := coremaestro.Trace{Scope: coremaestroScope(), Actor: actor, TaskClass: "code", Provider: "codex", Model: "gpt", Status: coremaestro.TraceSucceeded, Usage: coremaestro.Usage{CostUSD: 0.02}, Duration: time.Second, CorrelationID: fmt.Sprintf("c-%d", index), OccurredAt: now.Add(time.Duration(index) * time.Second), Version: 1}
		if err := service.RecordTrace(ctx, trace); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.RecordTrace(ctx, coremaestro.Trace{Scope: coremaestroScope(), Actor: actor, TaskClass: "code", Provider: "legacy", Status: coremaestro.TraceSucceeded, CorrelationID: "expired", OccurredAt: now.Add(-91 * 24 * time.Hour), Version: 1}); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 20; index++ {
		trace := coremaestro.Trace{Scope: coremaestroScope(), Actor: actor, TaskClass: "code", Provider: "claude", Model: "sonnet", Status: coremaestro.TraceFailed, Usage: coremaestro.Usage{CostUSD: 0.01}, Duration: time.Second, IncidentCount: 1, CorrelationID: fmt.Sprintf("f-%d", index), OccurredAt: now.Add(time.Duration(index) * time.Second), Version: 1}
		if err := service.RecordTrace(ctx, trace); err != nil {
			t.Fatal(err)
		}
	}
	cards, err := service.Scorecards(ctx, coremaestroScope(), "code")
	if err != nil || len(cards) != 3 {
		t.Fatalf("scorecards = %#v, %v", cards, err)
	}
	if cards[1].Provider != "codex" || cards[1].QualityScore != 1 || cards[1].SampleSize != 20 {
		t.Fatalf("codex scorecard = %#v", cards[1])
	}
	persisted, err := store.ListScorecards(ctx, coremaestroScope(), "code")
	if err != nil || len(persisted) != 3 {
		t.Fatalf("persisted scorecards = %#v, %v", persisted, err)
	}
	policy := coremaestro.RoutingPolicy{Mode: coremaestro.RoutingAutomatic, Allowed: []coremaestro.RoutingCandidate{{Provider: "codex", Model: "gpt", Capacity: 1}, {Provider: "claude", Model: "sonnet", Capacity: 1}}, Fallback: coremaestro.RoutingCandidate{Provider: "fake"}, MinimumSamples: 20, MinimumQuality: .8}
	decision, err := service.Route(ctx, coremaestro.RoutingDecision{Scope: coremaestroScope(), Actor: actor, TaskClass: "code", CorrelationID: "route-1"}, policy)
	if err != nil || !decision.Applied || decision.Selected.Provider != "codex" || decision.Fallback {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
	evaluation, err := service.EvaluateTrace(ctx, coremaestro.Trace{ID: "trace-evaluation", Scope: coremaestroScope(), Actor: actor, TaskClass: "code", Provider: "codex", Status: coremaestro.TraceSucceeded, CorrelationID: "eval", OccurredAt: now, Version: 1}, actor, nil)
	if err != nil || evaluation.Status != coremaestro.EvaluationPassed || evaluation.Score != 1 {
		t.Fatalf("evaluation = %#v, %v", evaluation, err)
	}
	if err := service.PurgeExpired(ctx); err != nil {
		t.Fatal(err)
	}
	traces, err := store.ListTraces(ctx, coremaestroScope(), time.Time{}, time.Time{})
	if err != nil || len(traces) != 40 {
		t.Fatalf("traces after retention = %d, %v", len(traces), err)
	}
}

func coremaestroScope() coreworkspace.Context { return coreworkspace.Context{} }

func TestObservabilityFallsBackWithoutComparableEvidence(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := appmaestro.NewObservabilityService(store, func() string { return "id" }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	policy := coremaestro.RoutingPolicy{Mode: coremaestro.RoutingAutomatic, Allowed: []coremaestro.RoutingCandidate{{Provider: "codex", Capacity: 1}}, Fallback: coremaestro.RoutingCandidate{Provider: "fake"}, MinimumSamples: 20, MinimumQuality: .8}
	decision, err := service.Route(ctx, coremaestro.RoutingDecision{Scope: coremaestroScope(), Actor: actor, TaskClass: "code", CorrelationID: "route-1"}, policy)
	if err != nil || !decision.Fallback || decision.Selected.Provider != "fake" {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
}

func TestObservabilityRequiresReplayAndApprovalForHarnessChanges(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sequence := 0
	service, err := appmaestro.NewObservabilityService(store, func() string { sequence++; return fmt.Sprintf("id-%d", sequence) }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	dataset, err := service.CreateDataset(ctx, appmaestro.CreateDatasetInput{Scope: coremaestroScope(), Actor: actor, Name: "routing", Rubric: "deterministic/v1", Cases: []coremaestro.EvaluationCase{{ID: "case-1", InputRef: "fixture:case-1", TaskClass: "code"}}})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.RecordReplay(ctx, appmaestro.RecordReplayInput{Scope: coremaestroScope(), Actor: actor, DatasetID: dataset.ID, Passed: true, Evidence: []coremaestro.Evidence{{Kind: "report", Ref: "replay:1"}}})
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := service.ProposeHarnessChange(ctx, appmaestro.ProposeHarnessChangeInput{Scope: coremaestroScope(), Actor: actor, Kind: "prompt", Reference: "prompt:v2", DatasetID: dataset.ID, ReplayID: replay.ID, Evidence: []coremaestro.Evidence{{Kind: "report", Ref: "comparison:1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.PromoteHarnessChange(ctx, proposal, actor, false); err == nil {
		t.Fatal("expected explicit approval to be required")
	}
	promoted, err := service.PromoteHarnessChange(ctx, proposal, actor, true)
	if err != nil || promoted.Status != coremaestro.HarnessChangePromoted {
		t.Fatalf("promoted = %#v, %v", promoted, err)
	}
	revoked, err := service.RevokeHarnessChange(ctx, promoted, actor)
	if err != nil || revoked.Status != coremaestro.HarnessChangeRevoked {
		t.Fatalf("revoked = %#v, %v", revoked, err)
	}
}
