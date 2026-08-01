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

func TestStorePersistsScopedEventsAndOutboxCursor(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	scope := coreworkspace.Context{}
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	now := time.Now().UTC()
	objective := coremaestro.Objective{ID: "objective-1", Scope: scope, Actor: actor, Intent: "improve tests", Status: coremaestro.ObjectivePendingApproval, CreatedAt: now, UpdatedAt: now, Version: 1}
	event := coremaestro.EventEnvelope{ID: "event-1", SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "objective", AggregateID: objective.ID, Type: "objective.created", Scope: scope, Actor: actor, ObjectiveID: objective.ID, Version: 1, CorrelationID: "correlation-1", OccurredAt: now}
	if err := store.CreateObjective(ctx, objective, []coremaestro.EventEnvelope{event}); err != nil {
		t.Fatal(err)
	}
	objective.Status, objective.Version, objective.UpdatedAt = coremaestro.ObjectiveApproved, 2, now.Add(time.Second)
	event2 := coremaestro.EventEnvelope{ID: "event-2", SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "objective", AggregateID: objective.ID, Type: "objective.approved", Scope: scope, Actor: actor, ObjectiveID: objective.ID, Version: 2, CorrelationID: "correlation-1", OccurredAt: objective.UpdatedAt}
	if err := store.UpdateObjective(ctx, objective, 1, []coremaestro.EventEnvelope{event2}); err != nil {
		t.Fatal(err)
	}
	events, next, err := store.ReadEvents(ctx, scope, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if next != "" || len(events) != 2 || events[0].Cursor == "" || events[0].Sequence != 1 || events[1].Sequence != 2 {
		t.Fatalf("events = %#v, next = %q", events, next)
	}
	pending, err := store.ReadOutbox(ctx, "test-consumer", 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("outbox = %#v, err = %v", pending, err)
	}
	if err := store.AcknowledgeOutbox(ctx, "test-consumer", pending[1].Cursor); err != nil {
		t.Fatal(err)
	}
	pending, err = store.ReadOutbox(ctx, "test-consumer", 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("outbox after acknowledge = %#v, err = %v", pending, err)
	}
}
