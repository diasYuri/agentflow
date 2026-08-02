package toolfabric

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestResolverPrefersProjectPolicyThenDeny(t *testing.T) {
	context := testPolicyContext()
	context.Scope.ProjectID = "legacy-0123456789abcdef"
	descriptor := testDescriptor()
	resolver := Resolver{Policies: []Policy{
		{ID: "workspace", Version: "1", Rules: []PolicyRule{{ID: "allow-read", Effect: PolicyAllow, WorkspaceID: coreworkspace.DefaultWorkspaceID, Capabilities: []string{"project.read"}, MaxRisk: RiskRead}}},
		{ID: "project", Version: "4", Rules: []PolicyRule{{ID: "deny-project", Effect: PolicyDeny, ProjectID: context.Scope.ProjectID, Capabilities: []string{"project.read"}, MaxRisk: RiskRead}}},
	}}
	decision, err := resolver.Resolve(context, descriptor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Applicable || decision.Allowed || decision.PolicyID != "project" || decision.RuleID != "deny-project" {
		t.Fatalf("unexpected decision: %#v", decision)
	}
}

func TestClassifyFailure(t *testing.T) {
	tests := []struct {
		name string
		kind FailureKind
		err  error
		want FailureClass
	}{
		{name: "input", kind: FailureInput, err: errors.New("bad input"), want: FailureClassInput},
		{name: "deadline", kind: FailureExecution, err: context.DeadlineExceeded, want: FailureClassTransient},
		{name: "unavailable", kind: FailureExecution, err: errors.New("provider unavailable"), want: FailureClassTransient},
		{name: "permanent", kind: FailureExecution, err: errors.New("invalid output"), want: FailureClassPermanent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ClassifyFailure(test.kind, test.err); got != test.want {
				t.Fatalf("class = %q, want %q", got, test.want)
			}
		})
	}
}

func TestResolverUsesGlobalRecoveryDefaults(t *testing.T) {
	resolver := Resolver{Policies: []Policy{{ID: "allow", Version: "1", Rules: []PolicyRule{{ID: "rule", Effect: PolicyAllow, Capabilities: []string{"project.read"}}}}}}
	decision, err := resolver.Resolve(testPolicyContext(), testDescriptor(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Recovery != DefaultRecoveryPolicy() {
		t.Fatalf("recovery defaults = %#v", decision.Recovery)
	}
}

func TestResolverRejectsExceededBudgetWithoutFallingBack(t *testing.T) {
	context := testPolicyContext()
	context.Budget.RemainingCost = 1
	resolver := Resolver{Policies: []Policy{{ID: "allow", Version: "1", Rules: []PolicyRule{{ID: "rule", Effect: PolicyAllow, Capabilities: []string{"project.read"}}}}}}
	decision, err := resolver.Resolve(context, testDescriptor(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Applicable || decision.Allowed {
		t.Fatalf("expected budget to make policy inapplicable: %#v", decision)
	}
}

func TestMaskResultRedactsSensitivePayload(t *testing.T) {
	result := MaskResult(Result{Payload: json.RawMessage(`{"value":"ok","nested":{"token":"private"}}`)})
	if !result.Masked || string(result.Payload) != `{"nested":{"token":"[REDACTED]"},"value":"ok"}` {
		t.Fatalf("unexpected masked result %s", result.Payload)
	}
}

func testPolicyContext() PolicyContext {
	return PolicyContext{Scope: coreworkspace.Context{}, Actor: maestro.Actor{ID: "user-1", Kind: maestro.ActorUser}, SessionID: "session-1"}
}

func testDescriptor() Descriptor {
	return Descriptor{Name: "agentflow.read_project", Version: "1", Capability: "project.read", SideEffect: SideEffectNone, Scope: ScopeProject, Risk: RiskRead, Idempotent: true, InputSchema: map[string]any{"type": "object"}}
}
