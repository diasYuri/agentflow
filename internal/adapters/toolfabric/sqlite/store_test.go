package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
)

func TestStorePersistsInvocationApprovalAndGrant(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	ids := 0
	store, err := NewStore(context.Background(), db, func() string { ids++; return fmt.Sprintf("id-%d", ids) }, now)
	if err != nil {
		t.Fatal(err)
	}
	invocation := persistedInvocation(now())
	if err := store.CreateToolInvocation(context.Background(), invocation); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendToolEvent(context.Background(), coretool.Event{InvocationID: invocation.ID, Type: "tool.invocation.created", Status: invocation.Status, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindToolInvocationByIdempotency(context.Background(), invocation.Context, invocation.IdempotencyKey)
	if err != nil || found.DescriptorVersion != "2" || found.PolicyVersion != "7" {
		t.Fatalf("unexpected stored invocation %#v %v", found, err)
	}
	approval := coretool.Approval{ID: "approval-1", InvocationID: invocation.ID, ActionDigest: invocation.ActionDigest, Status: coretool.ApprovalPending, ExpiresAt: now().Add(time.Minute)}
	if _, err := store.RequestToolApproval(context.Background(), approval); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveToolApproval(context.Background(), approval.ID, "approver-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeToolApproval(context.Background(), approval.ID, invocation, invocation.Context); err != nil {
		t.Fatal(err)
	}
	grant, err := store.GrantToolAccess(context.Background(), invocation, persistedDescriptor(), coretool.PolicyDecision{Allowed: true})
	if err != nil || grant.ID == "" {
		t.Fatalf("unexpected grant %#v %v", grant, err)
	}
	if err := store.RevokeToolGrant(context.Background(), grant); err != nil {
		t.Fatal(err)
	}
	var events, revoked int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tool_fabric_events`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("expected one event, got %d %v", events, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM tool_fabric_grants WHERE revoked_at IS NOT NULL`).Scan(&revoked); err != nil || revoked != 1 {
		t.Fatalf("expected revoked grant, got %d %v", revoked, err)
	}
}

func TestStorePersistsScopedIncidentAndRecoveryAttempt(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	store, err := NewStore(context.Background(), db, func() string { return "id" }, now)
	if err != nil {
		t.Fatal(err)
	}
	invocation := persistedInvocation(now())
	incident := coretool.Incident{ID: "incident-1", InvocationID: invocation.ID, Context: invocation.Context, PolicyID: invocation.PolicyID, PolicyVersion: invocation.PolicyVersion, Failure: coretool.Failure{Kind: coretool.FailureExecution, Class: coretool.FailureClassTransient, Message: "unavailable"}, Status: coretool.IncidentRecovering, Decision: coretool.RecoveryRetry, CreatedAt: now(), UpdatedAt: now()}
	if err := store.CreateToolIncident(context.Background(), incident); err != nil {
		t.Fatal(err)
	}
	attempt := coretool.RecoveryAttempt{ID: "attempt-1", IncidentID: incident.ID, InvocationID: invocation.ID, Number: 1, Action: coretool.RecoveryRetry, Failure: &incident.Failure, StartedAt: now(), FinishedAt: now()}
	if err := store.AppendToolRecoveryAttempt(context.Background(), attempt); err != nil {
		t.Fatal(err)
	}
	incident.Status = coretool.IncidentPaused
	incident.Decision = coretool.RecoveryPause
	if err := store.UpdateToolIncident(context.Background(), incident); err != nil {
		t.Fatal(err)
	}
	found, err := store.GetToolIncident(context.Background(), invocation.Context, incident.ID)
	if err != nil || found.Status != coretool.IncidentPaused || found.Failure.Class != coretool.FailureClassTransient {
		t.Fatalf("incident = %#v, err = %v", found, err)
	}
	incidents, err := store.ListToolIncidents(context.Background(), invocation.Context, 10)
	if err != nil || len(incidents) != 1 {
		t.Fatalf("incidents = %#v, err = %v", incidents, err)
	}
	digest, err := coretool.RecoveryActionDigest(incident, coretool.RecoveryRollback)
	if err != nil {
		t.Fatal(err)
	}
	approval := coretool.RecoveryApproval{ID: "recovery-approval-1", IncidentID: incident.ID, Action: coretool.RecoveryRollback, ActionDigest: digest, Context: invocation.Context, Status: coretool.ApprovalPending, ExpiresAt: now().Add(time.Minute)}
	if _, err := store.RequestToolRecoveryApproval(context.Background(), approval); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveToolRecoveryApproval(context.Background(), approval.ID, "approver-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeToolRecoveryApproval(context.Background(), approval.ID, incident, coretool.RecoveryRollback); err != nil {
		t.Fatal(err)
	}
	if err := store.PruneToolRecovery(context.Background(), now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetToolIncident(context.Background(), invocation.Context, incident.ID); err != coretool.ErrIncidentNotFound {
		t.Fatalf("pruned incident error = %v", err)
	}
}

func persistedInvocation(now time.Time) coretool.Invocation {
	context := coretool.PolicyContext{Actor: coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}, SessionID: "session-1"}
	return coretool.Invocation{ID: "invocation-1", Context: context, DescriptorName: "agentflow.read_project", DescriptorVersion: "2", Input: json.RawMessage(`{"path":"README.md"}`), ActionDigest: "digest", IdempotencyKey: "key", Status: coretool.InvocationPendingApproval, PolicyID: "policy-1", PolicyVersion: "7", CreatedAt: now, UpdatedAt: now}
}

func persistedDescriptor() coretool.Descriptor {
	return coretool.Descriptor{Name: "agentflow.read_project", Version: "2", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeSession, Risk: coretool.RiskRead, InputSchema: map[string]any{"type": "object"}}
}
