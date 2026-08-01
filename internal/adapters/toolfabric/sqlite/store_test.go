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

func persistedInvocation(now time.Time) coretool.Invocation {
	context := coretool.PolicyContext{Actor: coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}, SessionID: "session-1"}
	return coretool.Invocation{ID: "invocation-1", Context: context, DescriptorName: "agentflow.read_project", DescriptorVersion: "2", Input: json.RawMessage(`{"path":"README.md"}`), ActionDigest: "digest", IdempotencyKey: "key", Status: coretool.InvocationPendingApproval, PolicyID: "policy-1", PolicyVersion: "7", CreatedAt: now, UpdatedAt: now}
}

func persistedDescriptor() coretool.Descriptor {
	return coretool.Descriptor{Name: "agentflow.read_project", Version: "2", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeSession, Risk: coretool.RiskRead, InputSchema: map[string]any{"type": "object"}}
}
