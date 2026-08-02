package toolfabric_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	adapter "github.com/diasYuri/agentflow/internal/adapters/toolfabric"
	appfabric "github.com/diasYuri/agentflow/internal/app/toolfabric"
	"github.com/diasYuri/agentflow/internal/core/maestro"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestGatewayExecutesOnceMasksResultAndAuditsLifecycle(t *testing.T) {
	gateway, calls := newGateway(t, false, true)
	request := testRequest("key-1", "")
	invocation, err := gateway.Invoke(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if invocation.Status != coretool.InvocationSucceeded || invocation.GrantID == "" || invocation.Result == nil || string(invocation.Result.Payload) != `{"token":"[REDACTED]","value":"ok"}` {
		t.Fatalf("unexpected invocation: %#v", invocation)
	}
	second, err := gateway.Invoke(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != invocation.ID || *calls != 1 {
		t.Fatalf("idempotency failed: %#v calls=%d", second, *calls)
	}
}

func TestGatewayApprovalIsBoundToImmutableActionAndConsumedOnce(t *testing.T) {
	gateway, calls := newGateway(t, true, true)
	request := testRequest("key-approval", "")
	pending, err := gateway.Invoke(context.Background(), request)
	if !errors.Is(err, coretool.ErrApprovalRequired) || pending.ApprovalID == "" || pending.Status != coretool.InvocationPendingApproval {
		t.Fatalf("expected pending approval, got %#v %v", pending, err)
	}
	if _, err := gateway.Approve(context.Background(), request.Context, pending.ApprovalID); err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = pending.ApprovalID
	succeeded, err := gateway.Invoke(context.Background(), request)
	if err != nil || succeeded.Status != coretool.InvocationSucceeded || *calls != 1 {
		t.Fatalf("expected approved execution, got %#v %v calls=%d", succeeded, err, *calls)
	}
	request.IdempotencyKey = "another-key"
	request.ApprovalID = pending.ApprovalID
	_, err = gateway.Invoke(context.Background(), request)
	if !errors.Is(err, coretool.ErrApprovalAlreadyUsed) && !errors.Is(err, coretool.ErrApprovalRequired) {
		t.Fatalf("expected consumed approval rejection, got %v", err)
	}
}

func TestGatewayApprovalRejectsDifferentProjectOrSession(t *testing.T) {
	gateway, _ := newGateway(t, true, true)
	request := testRequest("cross-scope-approval", "")
	pending, err := gateway.Invoke(context.Background(), request)
	if !errors.Is(err, coretool.ErrApprovalRequired) {
		t.Fatalf("pending approval error = %v", err)
	}
	wrongProject := request.Context
	wrongProject.Scope.ProjectID = "legacy-fedcba9876543210"
	if _, err := gateway.Approve(context.Background(), wrongProject, pending.ApprovalID); !errors.Is(err, coretool.ErrInvocationNotFound) {
		t.Fatalf("cross-project approval error = %v", err)
	}
	wrongSession := request.Context
	wrongSession.SessionID = "session-2"
	if _, err := gateway.Approve(context.Background(), wrongSession, pending.ApprovalID); !errors.Is(err, coretool.ErrInvocationNotFound) {
		t.Fatalf("cross-session approval error = %v", err)
	}
	if _, err := gateway.Approve(context.Background(), request.Context, pending.ApprovalID); err != nil {
		t.Fatalf("matching scope approval error = %v", err)
	}
}

func TestGatewayEnforcesDescriptorScopeBeforePolicyOrExecution(t *testing.T) {
	tests := []struct {
		name       string
		descriptor coretool.Descriptor
		request    coretool.Request
		want       string
	}{
		{
			name:       "project requires project id",
			descriptor: coretool.Descriptor{Name: "project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, InputSchema: map[string]any{"type": "object"}},
			request:    coretool.Request{Context: coretool.PolicyContext{Actor: maestro.Actor{ID: "user-1", Kind: maestro.ActorUser}, SessionID: "session-1"}, Tool: "project", Input: json.RawMessage(`{}`), IdempotencyKey: "project-no-scope"},
			want:       "project context",
		},
		{
			name:       "session requires session id",
			descriptor: coretool.Descriptor{Name: "session", Version: "1", Capability: "session.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeSession, Risk: coretool.RiskRead, InputSchema: map[string]any{"type": "object"}},
			request:    coretool.Request{Context: coretool.PolicyContext{Actor: maestro.Actor{ID: "user-1", Kind: maestro.ActorUser}, TaskID: "task-1"}, Tool: "session", Input: json.RawMessage(`{}`), IdempotencyKey: "session-no-scope"},
			want:       "session context",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			registry, err := adapter.NewRegistry(test.descriptor)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			gateway, err := appfabric.NewGateway(registry, &revocableResolver{}, adapter.NewApprovalGate(time.Now), adapter.Broker{NewID: func() string { return "grant" }}, adapter.Executor{Handlers: map[string]adapter.ExecutorFunc{test.descriptor.Name: func(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error) {
				calls++
				return coretool.Result{Payload: json.RawMessage(`{}`)}, nil
			}}}, adapter.NewInvocationStore(), func() string { return "id" }, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := gateway.Invoke(context.Background(), test.request); err == nil || !strings.Contains(err.Error(), test.want) || calls != 0 {
				t.Fatalf("scope error = %v, executor calls = %d", err, calls)
			}
		})
	}
}

func TestGatewayPolicyDenialNeverCallsExecutor(t *testing.T) {
	gateway, calls := newGateway(t, false, false)
	invocation, err := gateway.Invoke(context.Background(), testRequest("key-denied", ""))
	if !errors.Is(err, coretool.ErrPolicyDenied) || invocation.Status != coretool.InvocationDenied || invocation.Failure == nil || invocation.Failure.Class != coretool.FailureClassPolicy || *calls != 0 {
		t.Fatalf("expected denied invocation, got %#v %v calls=%d", invocation, err, *calls)
	}
}

func TestGatewayCancelsInvocationWhenRecoveryFallbackIsCancel(t *testing.T) {
	descriptor := coretool.Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object"}}
	registry, err := adapter.NewRegistry(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC) }
	resolver := adapter.Resolver{Resolver: coretool.Resolver{Policies: []coretool.Policy{{ID: "policy", Version: "1", Rules: []coretool.PolicyRule{{ID: "allow", Effect: coretool.PolicyAllow, Capabilities: []string{"project.read"}, Recovery: coretool.RecoveryPolicy{Configured: true, MaxRetries: 0, Fallback: coretool.RecoveryCancel, ReplanRequiresApproval: true, RollbackRequiresApproval: true}}}}}}}
	store := adapter.NewInvocationStore()
	ids, calls := 0, 0
	gateway, err := appfabric.NewGateway(registry, resolver, adapter.NewApprovalGate(now), adapter.Broker{NewID: func() string { ids++; return fmt.Sprintf("id-%d", ids) }, Now: now}, adapter.Executor{Handlers: map[string]adapter.ExecutorFunc{descriptor.Name: func(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error) {
		calls++
		return coretool.Result{}, errors.New("executor unavailable")
	}}}, store, func() string { ids++; return fmt.Sprintf("id-%d", ids) }, now)
	if err != nil {
		t.Fatal(err)
	}
	invocation, err := gateway.Invoke(context.Background(), testRequest("cancel-fallback", ""))
	if err == nil || invocation.Status != coretool.InvocationCancelled || invocation.GrantID == "" || calls != 1 {
		t.Fatalf("invocation = %#v, err = %v, calls = %d", invocation, err, calls)
	}
	incidents, err := store.ListToolIncidents(context.Background(), invocation.Context, 10)
	if err != nil || len(incidents) != 1 || incidents[0].Status != coretool.IncidentCancelled || incidents[0].Decision != coretool.RecoveryCancel {
		t.Fatalf("incidents = %#v, err = %v", incidents, err)
	}
}

func TestGatewayRevocationBlocksNewInvocationAndGrant(t *testing.T) {
	descriptor := coretool.Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object"}}
	registry, err := adapter.NewRegistry(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &revocableResolver{}
	broker := &countingBroker{}
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	ids := 0
	gateway, err := appfabric.NewGateway(registry, resolver, adapter.NewApprovalGate(now), broker, adapter.Executor{Handlers: map[string]adapter.ExecutorFunc{descriptor.Name: func(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error) {
		return coretool.Result{Payload: json.RawMessage(`{"value":"ok"}`)}, nil
	}}}, adapter.NewInvocationStore(), func() string { ids++; return fmt.Sprintf("id-%d", ids) }, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.Invoke(context.Background(), testRequest("before-revoke", "")); err != nil {
		t.Fatal(err)
	}
	resolver.denied = true
	invocation, err := gateway.Invoke(context.Background(), testRequest("after-revoke", ""))
	if !errors.Is(err, coretool.ErrPolicyDenied) || invocation.Status != coretool.InvocationDenied || broker.grants != 1 {
		t.Fatalf("revocation must deny without a new grant: %#v %v grants=%d", invocation, err, broker.grants)
	}
}

func TestGatewayClassifiesExecutorFailureRetriesAndPausesIncident(t *testing.T) {
	descriptor := coretool.Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object"}}
	registry, err := adapter.NewRegistry(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	failure := &failingExecutor{}
	ids := 0
	gateway, err := appfabric.NewGateway(registry, &revocableResolver{}, adapter.NewApprovalGate(now), &countingBroker{}, failure, adapter.NewInvocationStore(), func() string { ids++; return fmt.Sprintf("id-%d", ids) }, now)
	if err != nil {
		t.Fatal(err)
	}
	request := testRequest("executor-failure", "")
	invocation, err := gateway.Invoke(context.Background(), request)
	if err == nil || invocation.Status != coretool.InvocationFailed || invocation.GrantID == "" || invocation.Failure == nil || invocation.Failure.Kind != coretool.FailureExecution || invocation.Failure.Class != coretool.FailureClassTransient || failure.calls != 3 {
		t.Fatalf("unexpected failed invocation %#v %v calls=%d", invocation, err, failure.calls)
	}
	if _, err := gateway.Invoke(context.Background(), request); err == nil || failure.calls != 3 {
		t.Fatalf("failure must be returned from the idempotent record without another execution: %v calls=%d", err, failure.calls)
	}
}

func TestGatewayResolvesIncidentWhenTransientRetrySucceeds(t *testing.T) {
	descriptor := coretool.Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object"}}
	registry, err := adapter.NewRegistry(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	store := adapter.NewInvocationStore()
	calls, ids := 0, 0
	gateway, err := appfabric.NewGateway(registry, &revocableResolver{}, adapter.NewApprovalGate(now), adapter.Broker{NewID: func() string { ids++; return fmt.Sprintf("id-%d", ids) }, Now: now}, adapter.Executor{Handlers: map[string]adapter.ExecutorFunc{descriptor.Name: func(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error) {
		calls++
		if calls < 3 {
			return coretool.Result{}, errors.New("executor unavailable")
		}
		return coretool.Result{Payload: json.RawMessage(`{"value":"ok"}`)}, nil
	}}}, store, func() string { ids++; return fmt.Sprintf("id-%d", ids) }, now)
	if err != nil {
		t.Fatal(err)
	}
	invocation, err := gateway.Invoke(context.Background(), testRequest("retry-success", ""))
	if err != nil || invocation.Status != coretool.InvocationSucceeded || calls != 3 {
		t.Fatalf("invocation = %#v, err = %v, calls = %d", invocation, err, calls)
	}
	incidents, err := store.ListToolIncidents(context.Background(), invocation.Context, 10)
	if err != nil || len(incidents) != 1 || incidents[0].Status != coretool.IncidentResolved {
		t.Fatalf("incidents = %#v, err = %v", incidents, err)
	}
	if attempts := store.RecoveryAttempts(); len(attempts) != 2 || attempts[0].Action != coretool.RecoveryRetry {
		t.Fatalf("attempts = %#v", attempts)
	}
}

func TestRecoveryApprovalIsBoundToIncidentActionAndConsumedOnce(t *testing.T) {
	store := adapter.NewInvocationStore()
	policy := testRequest("recovery-approval", "").Context
	now := time.Now().UTC()
	incident := coretool.Incident{ID: "incident-1", InvocationID: "invocation-1", Context: policy, PolicyID: "policy", PolicyVersion: "1", Failure: coretool.Failure{Kind: coretool.FailureExecution, Class: coretool.FailureClassTransient, Message: "unavailable"}, Status: coretool.IncidentPaused, Decision: coretool.RecoveryPause, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateToolIncident(context.Background(), incident); err != nil {
		t.Fatal(err)
	}
	ids := 0
	service, err := appfabric.NewRecoveryService(store, store, func() string { ids++; return fmt.Sprintf("approval-%d", ids) }, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	approval, err := service.RequestApproval(context.Background(), policy, incident.ID, coretool.RecoveryRollback, coretool.DefaultRecoveryPolicy())
	if err != nil || approval.Status != coretool.ApprovalPending {
		t.Fatalf("approval = %#v, err = %v", approval, err)
	}
	if _, err := service.Approve(context.Background(), policy, approval.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConsumeApproval(context.Background(), policy, approval.ID, incident.ID, coretool.RecoveryRollback); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConsumeApproval(context.Background(), policy, approval.ID, incident.ID, coretool.RecoveryRollback); !errors.Is(err, coretool.ErrApprovalAlreadyUsed) {
		t.Fatalf("reused approval error = %v", err)
	}
}

func newGateway(t *testing.T, approval, allowed bool) (*appfabric.Gateway, *int) {
	t.Helper()
	descriptor := coretool.Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: coretool.SideEffectNone, Scope: coretool.ScopeProject, Risk: coretool.RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object", "required": []string{"path"}, "properties": map[string]any{"path": map[string]any{"type": "string"}}, "additionalProperties": false}, OutputSchema: map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}}}
	registry, err := adapter.NewRegistry(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	effect := coretool.PolicyDeny
	if allowed {
		effect = coretool.PolicyAllow
	}
	resolver := adapter.Resolver{Resolver: coretool.Resolver{Policies: []coretool.Policy{{ID: "test-policy", Version: "1", Rules: []coretool.PolicyRule{{ID: "rule", Effect: effect, Capabilities: []string{"project.read"}, ApprovalRequired: approval}}}}}}
	now := func() time.Time { return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC) }
	calls := 0
	executor := adapter.Executor{Handlers: map[string]adapter.ExecutorFunc{descriptor.Name: func(_ context.Context, _ coretool.Descriptor, _ coretool.Invocation, _ coretool.SecretGrant) (coretool.Result, error) {
		calls++
		return coretool.Result{Payload: json.RawMessage(`{"value":"ok","token":"private"}`)}, nil
	}}}
	ids := 0
	newID := func() string { ids++; return fmt.Sprintf("id-%d", ids) }
	gateway, err := appfabric.NewGateway(registry, resolver, adapter.NewApprovalGate(now), adapter.Broker{NewID: newID, Now: now}, executor, adapter.NewInvocationStore(), newID, now)
	if err != nil {
		t.Fatal(err)
	}
	return gateway, &calls
}

func testRequest(key, approvalID string) coretool.Request {
	return coretool.Request{Context: coretool.PolicyContext{Scope: coreworkspace.Context{ProjectID: "legacy-0123456789abcdef"}, Actor: maestro.Actor{ID: "user-1", Kind: maestro.ActorUser}, SessionID: "session-1", Budget: coretool.Budget{MaxResultBytes: 1024}}, Tool: "agentflow.read_project", Input: json.RawMessage(`{"path":"README.md"}`), IdempotencyKey: key, ApprovalID: approvalID}
}

type revocableResolver struct{ denied bool }

func (r *revocableResolver) ResolveToolPolicy(_ context.Context, _ coretool.PolicyContext, _ coretool.Descriptor, _ int64) (coretool.PolicyDecision, error) {
	return coretool.PolicyDecision{Applicable: true, Allowed: !r.denied, PolicyID: "policy", PolicyVersion: "1", Reason: "policy"}, nil
}

type countingBroker struct{ grants int }

func (b *countingBroker) GrantToolAccess(_ context.Context, invocation coretool.Invocation, descriptor coretool.Descriptor, _ coretool.PolicyDecision) (coretool.SecretGrant, error) {
	b.grants++
	return coretool.SecretGrant{ID: fmt.Sprintf("grant-%d", b.grants), InvocationID: invocation.ID, Capabilities: []string{descriptor.Capability}, ExpiresAt: time.Date(2026, 8, 1, 13, 0, 0, 0, time.UTC)}, nil
}

func (*countingBroker) RevokeToolGrant(context.Context, coretool.SecretGrant) error { return nil }

type failingExecutor struct{ calls int }

func (e *failingExecutor) ExecuteTool(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error) {
	e.calls++
	return coretool.Result{}, errors.New("executor unavailable")
}
