package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestStorePersistsTraceEvaluationAndRoutingDecision(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	scope := coreworkspace.Context{}
	trace := coremaestro.Trace{ID: "trace-1", Scope: scope, Actor: actor, TaskClass: "code", Provider: "fake", Status: coremaestro.TraceSucceeded, CorrelationID: "corr", OccurredAt: now, Version: 1}
	if err := store.SaveTrace(ctx, trace); err != nil {
		t.Fatal(err)
	}
	traces, err := store.ListTraces(ctx, scope, time.Time{}, time.Time{})
	if err != nil || len(traces) != 1 || traces[0].ID != trace.ID {
		t.Fatalf("traces = %#v, %v", traces, err)
	}
	evaluation := coremaestro.Evaluation{ID: "evaluation-1", TraceID: trace.ID, Scope: scope, Actor: actor, ObjectiveID: "objective-1", OutputRef: "output", Status: coremaestro.EvaluationPassed, Rubric: "deterministic/v1", Score: 1, Confidence: 1, CreatedAt: now, Version: 1}
	if err := store.SaveEvaluationRecord(ctx, evaluation); err != nil {
		t.Fatal(err)
	}
	evaluations, err := store.ListEvaluationRecords(ctx, scope, trace.ID)
	if err != nil || len(evaluations) != 1 || evaluations[0].TraceID != trace.ID {
		t.Fatalf("evaluations = %#v, %v", evaluations, err)
	}
	decision := coremaestro.RoutingDecision{ID: "route-1", Scope: scope, Actor: actor, TaskClass: "code", Mode: coremaestro.RoutingShadow, Selected: coremaestro.RoutingCandidate{Provider: "fake"}, Reason: "shadow", CorrelationID: "corr", CreatedAt: now, Version: 1}
	if err := store.SaveRoutingDecision(ctx, decision); err != nil {
		t.Fatal(err)
	}
	decisions, err := store.ListRoutingDecisions(ctx, scope, "code", 10)
	if err != nil || len(decisions) != 1 || decisions[0].ID != decision.ID {
		t.Fatalf("decisions = %#v, %v", decisions, err)
	}
}
