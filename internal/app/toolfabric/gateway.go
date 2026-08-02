package toolfabric

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

type IDGenerator func() string
type Clock func() time.Time

type Gateway struct {
	registry    ports.ToolRegistry
	policy      ports.ToolPolicyResolver
	approvals   ports.ToolApprovalGate
	broker      ports.ToolSecretBroker
	executor    ports.ToolExecutor
	store       ports.ToolInvocationStore
	newID       IDGenerator
	now         Clock
	approvalTTL time.Duration
}

func NewGateway(registry ports.ToolRegistry, policy ports.ToolPolicyResolver, approvals ports.ToolApprovalGate, broker ports.ToolSecretBroker, executor ports.ToolExecutor, store ports.ToolInvocationStore, newID IDGenerator, now Clock) (*Gateway, error) {
	if registry == nil || policy == nil || approvals == nil || broker == nil || executor == nil || store == nil || newID == nil {
		return nil, fmt.Errorf("tool gateway dependencies are required")
	}
	if now == nil {
		now = time.Now
	}
	return &Gateway{registry: registry, policy: policy, approvals: approvals, broker: broker, executor: executor, store: store, newID: newID, now: now, approvalTTL: 15 * time.Minute}, nil
}

func (g *Gateway) Invoke(ctx context.Context, request coretool.Request) (coretool.Invocation, error) {
	if err := request.Validate(); err != nil {
		return coretool.Invocation{}, err
	}
	existing, lookupErr := g.store.FindToolInvocationByIdempotency(ctx, request.Context, request.IdempotencyKey)
	if lookupErr == nil && !(existing.Status == coretool.InvocationPendingApproval && strings.TrimSpace(request.ApprovalID) != "") {
		return existing, invocationError(existing)
	}
	if lookupErr != nil && !errors.Is(lookupErr, coretool.ErrInvocationNotFound) {
		return coretool.Invocation{}, lookupErr
	}
	descriptor, err := g.registry.GetTool(ctx, request.Tool)
	if err != nil {
		return coretool.Invocation{}, err
	}
	if err := descriptor.Validate(); err != nil {
		return coretool.Invocation{}, err
	}
	if err := descriptor.ValidateInvocationContext(request.Context); err != nil {
		return coretool.Invocation{}, err
	}
	var input any
	if err := json.Unmarshal(request.Input, &input); err != nil {
		return coretool.Invocation{}, fmt.Errorf("decode tool input: %w", err)
	}
	if err := validateInput(input, descriptor.InputSchema); err != nil {
		return coretool.Invocation{}, err
	}
	decision, err := g.policy.ResolveToolPolicy(ctx, request.Context, descriptor, request.EstimatedCost)
	if err != nil {
		return coretool.Invocation{}, err
	}
	invocation, err := g.newInvocation(request, descriptor, decision)
	if err != nil {
		return coretool.Invocation{}, err
	}
	resuming := lookupErr == nil
	if resuming {
		if existing.ActionDigest != invocation.ActionDigest {
			return existing, fmt.Errorf("idempotency key is bound to a different tool action")
		}
		invocation = existing
	}
	if !decision.Applicable || !decision.Allowed {
		if resuming {
			if err := g.transition(ctx, &invocation, coretool.InvocationDenied); err != nil {
				return coretool.Invocation{}, err
			}
			invocation.Failure = &coretool.Failure{Kind: coretool.FailurePolicy, Class: coretool.FailureClassPolicy, Message: decision.Reason}
			if err := g.store.UpdateToolInvocation(ctx, invocation); err != nil {
				return coretool.Invocation{}, err
			}
			return invocation, coretool.ErrPolicyDenied
		}
		invocation.Status = coretool.InvocationDenied
		invocation.Failure = &coretool.Failure{Kind: coretool.FailurePolicy, Class: coretool.FailureClassPolicy, Message: decision.Reason}
		if err := g.create(ctx, invocation); err != nil {
			return coretool.Invocation{}, err
		}
		return invocation, coretool.ErrPolicyDenied
	}
	if decision.ApprovalRequired && strings.TrimSpace(request.ApprovalID) == "" {
		if resuming {
			return invocation, coretool.ErrApprovalRequired
		}
		invocation.Status = coretool.InvocationPendingApproval
		if err := g.create(ctx, invocation); err != nil {
			return coretool.Invocation{}, err
		}
		approval, err := g.approvals.RequestToolApproval(ctx, coretool.Approval{ID: g.newID(), InvocationID: invocation.ID, ActionDigest: invocation.ActionDigest, Status: coretool.ApprovalPending, ExpiresAt: g.now().UTC().Add(g.approvalTTL)})
		if err != nil {
			return invocation, err
		}
		invocation.ApprovalID = approval.ID
		invocation.UpdatedAt = g.now().UTC()
		if err := g.store.UpdateToolInvocation(ctx, invocation); err != nil {
			return coretool.Invocation{}, err
		}
		return invocation, coretool.ErrApprovalRequired
	}
	if decision.ApprovalRequired {
		if !resuming {
			invocation.Status = coretool.InvocationPendingApproval
			if err := g.create(ctx, invocation); err != nil {
				return coretool.Invocation{}, err
			}
		}
		approval, err := g.approvals.ConsumeToolApproval(ctx, request.ApprovalID, invocation, request.Context)
		if err != nil {
			return g.fail(ctx, invocation, coretool.FailureApproval, err)
		}
		invocation.ApprovalID = approval.ID
		if err := g.transition(ctx, &invocation, coretool.InvocationPending); err != nil {
			return coretool.Invocation{}, err
		}
	} else {
		if resuming {
			return invocation, invocationError(invocation)
		}
		invocation.Status = coretool.InvocationPending
		if err := g.create(ctx, invocation); err != nil {
			return coretool.Invocation{}, err
		}
	}
	if err := g.transition(ctx, &invocation, coretool.InvocationRunning); err != nil {
		return coretool.Invocation{}, err
	}
	result, err := g.executeWithRecovery(ctx, &invocation, descriptor, decision, request.Context.Budget.MaxResultBytes)
	if err != nil {
		var fallback *recoveryFallbackError
		if errors.As(err, &fallback) && fallback.action == coretool.RecoveryCancel {
			invocation.Failure = &coretool.Failure{Kind: coretool.FailureExecution, Class: coretool.ClassifyFailure(coretool.FailureExecution, fallback.cause), Message: fallback.cause.Error()}
			if transitionErr := g.transition(ctx, &invocation, coretool.InvocationCancelled); transitionErr != nil {
				return coretool.Invocation{}, transitionErr
			}
			return invocation, InvocationError{Failure: *invocation.Failure, Cause: err}
		}
		kind := coretool.FailureExecution
		if errors.Is(err, coretool.ErrGrantExpired) {
			kind = coretool.FailureGrant
		}
		return g.fail(ctx, invocation, kind, err)
	}
	invocation.Result = &result
	if err := g.transition(ctx, &invocation, coretool.InvocationSucceeded); err != nil {
		return coretool.Invocation{}, err
	}
	return invocation, nil
}

func (g *Gateway) List(ctx context.Context, policy coretool.PolicyContext) ([]coretool.Descriptor, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	return g.registry.ListTools(ctx, policy)
}

func (g *Gateway) EffectivePolicy(ctx context.Context, policy coretool.PolicyContext, tool string, estimatedCost int64) (coretool.PolicyDecision, error) {
	if err := policy.Validate(); err != nil {
		return coretool.PolicyDecision{}, err
	}
	descriptor, err := g.registry.GetTool(ctx, tool)
	if err != nil {
		return coretool.PolicyDecision{}, err
	}
	return g.policy.ResolveToolPolicy(ctx, policy, descriptor, estimatedCost)
}

func (g *Gateway) Get(ctx context.Context, policy coretool.PolicyContext, id string) (coretool.Invocation, error) {
	if err := policy.Validate(); err != nil {
		return coretool.Invocation{}, err
	}
	if strings.TrimSpace(id) == "" {
		return coretool.Invocation{}, fmt.Errorf("tool invocation id is required")
	}
	return g.store.GetToolInvocation(ctx, policy, id)
}

func (g *Gateway) Approve(ctx context.Context, policy coretool.PolicyContext, approvalID string) (coretool.Approval, error) {
	if err := policy.Validate(); err != nil {
		return coretool.Approval{}, err
	}
	if strings.TrimSpace(approvalID) == "" {
		return coretool.Approval{}, fmt.Errorf("tool approval id is required")
	}
	approval, err := g.approvals.GetToolApproval(ctx, approvalID)
	if err != nil {
		return coretool.Approval{}, err
	}
	if _, err := g.store.GetToolInvocationForApproval(ctx, policy, approval.InvocationID); err != nil {
		return coretool.Approval{}, err
	}
	return g.approvals.ApproveToolApproval(ctx, approvalID, policy.Actor.ID)
}

func validateInput(input any, schema map[string]any) error {
	if err := workflow.ValidateSchema(input, schema, "tool.input"); err != nil {
		return fmt.Errorf("validate tool input: %w", err)
	}
	return nil
}

func (g *Gateway) newInvocation(request coretool.Request, descriptor coretool.Descriptor, decision coretool.PolicyDecision) (coretool.Invocation, error) {
	digest, err := coretool.ActionDigest(descriptor, request.Input)
	if err != nil {
		return coretool.Invocation{}, err
	}
	now := g.now().UTC()
	return coretool.Invocation{ID: g.newID(), Context: request.Context, DescriptorName: descriptor.Name, DescriptorVersion: descriptor.Version, Input: request.Input, ActionDigest: digest, IdempotencyKey: request.IdempotencyKey, PolicyID: decision.PolicyID, PolicyVersion: decision.PolicyVersion, CreatedAt: now, UpdatedAt: now}, nil
}

func (g *Gateway) create(ctx context.Context, invocation coretool.Invocation) error {
	if err := invocation.Validate(); err != nil {
		return err
	}
	if err := g.store.CreateToolInvocation(ctx, invocation); err != nil {
		return err
	}
	return g.store.AppendToolEvent(ctx, coretool.Event{InvocationID: invocation.ID, Type: "tool.invocation.created", Status: invocation.Status, OccurredAt: invocation.CreatedAt, CorrelationID: invocation.Context.CorrelationID})
}

func (g *Gateway) transition(ctx context.Context, invocation *coretool.Invocation, status coretool.InvocationStatus) error {
	if !invocation.Status.CanTransition(status) {
		return coretool.ErrInvalidTransition
	}
	invocation.Status = status
	invocation.UpdatedAt = g.now().UTC()
	if err := g.store.UpdateToolInvocation(ctx, *invocation); err != nil {
		return err
	}
	return g.store.AppendToolEvent(ctx, coretool.Event{InvocationID: invocation.ID, Type: "tool.invocation." + string(status), Status: status, OccurredAt: invocation.UpdatedAt, CorrelationID: invocation.Context.CorrelationID})
}

func (g *Gateway) fail(ctx context.Context, invocation coretool.Invocation, kind coretool.FailureKind, cause error) (coretool.Invocation, error) {
	invocation.Failure = &coretool.Failure{Kind: kind, Class: coretool.ClassifyFailure(kind, cause), Message: cause.Error()}
	if err := g.transition(ctx, &invocation, coretool.InvocationFailed); err != nil {
		return coretool.Invocation{}, err
	}
	return invocation, InvocationError{Failure: *invocation.Failure, Cause: cause}
}

func (g *Gateway) executeWithRecovery(ctx context.Context, invocation *coretool.Invocation, descriptor coretool.Descriptor, decision coretool.PolicyDecision, maxResultBytes int64) (coretool.Result, error) {
	recovery := decision.Recovery.Normalize()
	var incident *coretool.Incident
	store, persistsRecovery := g.store.(ports.ToolRecoveryStore)
	for attempt := 0; ; attempt++ {
		grant, err := g.broker.GrantToolAccess(ctx, *invocation, descriptor, decision)
		if err == nil {
			err = grant.ValidFor(*invocation, descriptor.Capability, g.now().UTC())
		}
		if err == nil {
			invocation.GrantID = grant.ID
			err = g.store.UpdateToolInvocation(ctx, *invocation)
		}
		var result coretool.Result
		if err == nil {
			result, err = g.executor.ExecuteTool(ctx, descriptor, *invocation, grant)
			if err == nil {
				result = coretool.MaskResult(result)
				err = result.Validate(descriptor.OutputSchema, maxResultBytes)
			}
		}
		if grant.ID != "" {
			_ = g.broker.RevokeToolGrant(context.WithoutCancel(ctx), grant)
		}
		if err == nil {
			if incident != nil {
				incident.Status, incident.Decision, incident.UpdatedAt = coretool.IncidentResolved, coretool.RecoveryRetry, g.now().UTC()
				if updateErr := store.UpdateToolIncident(ctx, *incident); updateErr != nil {
					return coretool.Result{}, updateErr
				}
			}
			return result, nil
		}

		kind := coretool.FailureExecution
		if grant.ID == "" || errors.Is(err, coretool.ErrGrantExpired) {
			kind = coretool.FailureGrant
		}
		failure := coretool.Failure{Kind: kind, Class: coretool.ClassifyFailure(kind, err), Message: err.Error()}
		canRetry := descriptor.Idempotent && failure.Class.Retryable() && attempt < recovery.MaxRetries
		if persistsRecovery && incident == nil {
			created := coretool.Incident{ID: g.newID(), InvocationID: invocation.ID, Context: invocation.Context, PolicyID: invocation.PolicyID, PolicyVersion: invocation.PolicyVersion, Failure: failure, Status: coretool.IncidentRecovering, Decision: coretool.RecoveryRetry, Evidence: []string{failure.Message}, CreatedAt: g.now().UTC(), UpdatedAt: g.now().UTC()}
			if createErr := store.CreateToolIncident(ctx, created); createErr != nil {
				return coretool.Result{}, createErr
			}
			if pruneErr := store.PruneToolRecovery(ctx, g.now().UTC().AddDate(0, 0, -90)); pruneErr != nil {
				return coretool.Result{}, pruneErr
			}
			incident = &created
		}
		if incident != nil {
			action := coretool.RecoveryRetry
			if !canRetry {
				action = recovery.Fallback
			}
			recoveryAttempt := coretool.RecoveryAttempt{ID: g.newID(), IncidentID: incident.ID, InvocationID: invocation.ID, Number: attempt + 1, Action: action, Failure: &failure, StartedAt: g.now().UTC(), FinishedAt: g.now().UTC()}
			if appendErr := store.AppendToolRecoveryAttempt(ctx, recoveryAttempt); appendErr != nil {
				return coretool.Result{}, appendErr
			}
		}
		if canRetry {
			continue
		}
		if incident != nil {
			incident.Status, incident.Decision, incident.UpdatedAt = incidentStatus(recovery.Fallback), recovery.Fallback, g.now().UTC()
			if updateErr := store.UpdateToolIncident(ctx, *incident); updateErr != nil {
				return coretool.Result{}, updateErr
			}
		}
		if recovery.Fallback == coretool.RecoveryCancel {
			return coretool.Result{}, &recoveryFallbackError{action: recovery.Fallback, cause: err}
		}
		return coretool.Result{}, err
	}
}

func incidentStatus(action coretool.RecoveryAction) coretool.IncidentStatus {
	switch action {
	case coretool.RecoveryCancel:
		return coretool.IncidentCancelled
	case coretool.RecoveryFail:
		return coretool.IncidentFailed
	default:
		return coretool.IncidentPaused
	}
}

type recoveryFallbackError struct {
	action coretool.RecoveryAction
	cause  error
}

func (e *recoveryFallbackError) Error() string { return e.cause.Error() }
func (e *recoveryFallbackError) Unwrap() error { return e.cause }

type InvocationError struct {
	Failure coretool.Failure
	Cause   error
}

func (e InvocationError) Error() string { return e.Failure.Message }
func (e InvocationError) Unwrap() error { return e.Cause }

func invocationError(invocation coretool.Invocation) error {
	if invocation.Status == coretool.InvocationSucceeded {
		return nil
	}
	if invocation.Status == coretool.InvocationPendingApproval {
		return coretool.ErrApprovalRequired
	}
	if invocation.Status == coretool.InvocationDenied {
		return coretool.ErrPolicyDenied
	}
	if invocation.Failure != nil {
		return InvocationError{Failure: *invocation.Failure}
	}
	return nil
}
