package ports

import (
	"context"

	"github.com/diasYuri/agentflow/internal/core/toolfabric"
)

type ToolRegistry interface {
	ListTools(context.Context, toolfabric.PolicyContext) ([]toolfabric.Descriptor, error)
	GetTool(context.Context, string) (toolfabric.Descriptor, error)
}

type ToolPolicyResolver interface {
	ResolveToolPolicy(context.Context, toolfabric.PolicyContext, toolfabric.Descriptor, int64) (toolfabric.PolicyDecision, error)
}

type ToolApprovalGate interface {
	RequestToolApproval(context.Context, toolfabric.Approval) (toolfabric.Approval, error)
	GetToolApproval(context.Context, string) (toolfabric.Approval, error)
	ApproveToolApproval(context.Context, string, string) (toolfabric.Approval, error)
	ConsumeToolApproval(context.Context, string, toolfabric.Invocation, toolfabric.PolicyContext) (toolfabric.Approval, error)
}

type ToolSecretBroker interface {
	GrantToolAccess(context.Context, toolfabric.Invocation, toolfabric.Descriptor, toolfabric.PolicyDecision) (toolfabric.SecretGrant, error)
	RevokeToolGrant(context.Context, toolfabric.SecretGrant) error
}

type ToolExecutor interface {
	ExecuteTool(context.Context, toolfabric.Descriptor, toolfabric.Invocation, toolfabric.SecretGrant) (toolfabric.Result, error)
}

type ToolInvocationStore interface {
	FindToolInvocationByIdempotency(context.Context, toolfabric.PolicyContext, string) (toolfabric.Invocation, error)
	CreateToolInvocation(context.Context, toolfabric.Invocation) error
	UpdateToolInvocation(context.Context, toolfabric.Invocation) error
	AppendToolEvent(context.Context, toolfabric.Event) error
	GetToolInvocation(context.Context, toolfabric.PolicyContext, string) (toolfabric.Invocation, error)
	GetToolInvocationForApproval(context.Context, toolfabric.PolicyContext, string) (toolfabric.Invocation, error)
}
