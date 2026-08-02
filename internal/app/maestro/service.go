package maestro

import (
	"context"
	"fmt"
	"strings"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type IDGenerator func() string
type Clock func() time.Time

type Service struct {
	repository ports.MaestroRepository
	planner    ports.MaestroPlanner
	policy     ports.MaestroPolicy
	evaluator  ports.MaestroEvaluator
	telemetry  *ObservabilityService
	routing    coremaestro.RoutingPolicy
	newID      IDGenerator
	now        Clock
}

func (s *Service) SetRouting(telemetry *ObservabilityService, policy coremaestro.RoutingPolicy) error {
	if telemetry == nil {
		return fmt.Errorf("maestro routing telemetry is required")
	}
	if err := policy.Validate(); err != nil {
		return err
	}
	s.telemetry, s.routing = telemetry, policy
	return nil
}

func NewService(repository ports.MaestroRepository, planner ports.MaestroPlanner, policy ports.MaestroPolicy, evaluator ports.MaestroEvaluator, newID IDGenerator, now Clock) (*Service, error) {
	if repository == nil {
		return nil, fmt.Errorf("maestro repository is required")
	}
	if newID == nil {
		return nil, fmt.Errorf("maestro id generator is required")
	}
	if now == nil {
		now = time.Now
	}
	return &Service{repository: repository, planner: planner, policy: policy, evaluator: evaluator, newID: newID, now: now}, nil
}

type CreateObjectiveInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	Intent        string
	Policy        coremaestro.PolicyContext
	CorrelationID string
}

func (s *Service) CreateObjective(ctx context.Context, input CreateObjectiveInput) (coremaestro.Objective, error) {
	now := s.now().UTC()
	objective := coremaestro.Objective{
		ID: s.newID(), Scope: input.Scope.Normalize(), Actor: input.Actor, Intent: strings.TrimSpace(input.Intent), Policy: input.Policy,
		Status: coremaestro.ObjectivePendingApproval, CreatedAt: now, UpdatedAt: now, Version: 1,
	}
	if err := objective.Validate(); err != nil {
		return coremaestro.Objective{}, err
	}
	event := s.objectiveEvent(objective, "objective.created", input.CorrelationID, "", nil)
	if err := s.repository.CreateObjective(ctx, objective, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Objective{}, err
	}
	return objective, nil
}

func (s *Service) GetObjective(ctx context.Context, scope coreworkspace.Context, id string) (coremaestro.Objective, error) {
	if strings.TrimSpace(id) == "" {
		return coremaestro.Objective{}, fmt.Errorf("objective id is required")
	}
	return s.repository.GetObjective(ctx, scope.Normalize(), id)
}

func (s *Service) ListObjectives(ctx context.Context, scope coreworkspace.Context, cursor string, limit int) ([]coremaestro.Objective, string, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.repository.ListObjectives(ctx, scope.Normalize(), cursor, limit)
}

type ApproveObjectiveInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	CorrelationID string
}

func (s *Service) ApproveObjective(ctx context.Context, input ApproveObjectiveInput) (coremaestro.Objective, error) {
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	if objective.Status != coremaestro.ObjectivePendingApproval {
		return coremaestro.Objective{}, coremaestro.ErrInvalidTransition
	}
	decision := coremaestro.PolicyDecision{Rule: "manual_approval", Summary: "objective approved by actor", ApprovalRequired: true}
	if s.policy != nil {
		decision, err = s.policy.Decide(ctx, objective)
		if err != nil {
			return coremaestro.Objective{}, fmt.Errorf("decide objective policy: %w", err)
		}
		if strings.TrimSpace(decision.Rule) == "" {
			decision.Rule = "policy"
		}
		if strings.TrimSpace(decision.Summary) == "" {
			decision.Summary = "policy approved objective"
		}
	}
	actor := input.Actor
	if err := actor.Validate(); err != nil {
		return coremaestro.Objective{}, err
	}
	decisionRecord := coremaestro.Decision{
		ID: s.newID(), Scope: objective.Scope, Actor: actor, ObjectiveID: objective.ID, Rule: decision.Rule, Reason: decision.Summary, Outcome: "approved", CreatedAt: s.now().UTC(), Version: 1,
	}
	decisionEvent := s.decisionEvent(decisionRecord, "decision.recorded", input.CorrelationID)
	if err := s.repository.SaveDecision(ctx, decisionRecord, []coremaestro.EventEnvelope{decisionEvent}); err != nil {
		return coremaestro.Objective{}, err
	}
	next, err := transition(objective, coremaestro.ObjectiveApproved, s.now().UTC())
	if err != nil {
		return coremaestro.Objective{}, err
	}
	event := s.objectiveEvent(next, "objective.approved", input.CorrelationID, decisionRecord.ID, map[string]any{"rule": decision.Rule})
	event.Actor = actor
	if err := s.repository.UpdateObjective(ctx, next, objective.Version, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Objective{}, err
	}
	return next, nil
}

type ObjectiveActionInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	CorrelationID string
}

func (s *Service) PauseObjective(ctx context.Context, input ObjectiveActionInput) (coremaestro.Objective, error) {
	return s.changeObjectiveStatus(ctx, input, coremaestro.ObjectivePaused, "objective.paused")
}

func (s *Service) CancelObjective(ctx context.Context, input ObjectiveActionInput) (coremaestro.Objective, error) {
	return s.changeObjectiveStatus(ctx, input, coremaestro.ObjectiveCancelled, "objective.cancelled")
}

type FailObjectiveInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	Reason        string
	CorrelationID string
}

func (s *Service) FailObjective(ctx context.Context, input FailObjectiveInput) (coremaestro.Objective, error) {
	if strings.TrimSpace(input.Reason) == "" {
		return coremaestro.Objective{}, fmt.Errorf("objective failure reason is required")
	}
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Objective{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	next, err := transition(objective, coremaestro.ObjectiveEvaluationFailed, s.now().UTC())
	if err != nil {
		return coremaestro.Objective{}, err
	}
	next.FailureReason = input.Reason
	event := s.objectiveEvent(next, "objective.failed", input.CorrelationID, "", map[string]any{"error": input.Reason})
	event.Actor = input.Actor
	if err := s.repository.UpdateObjective(ctx, next, objective.Version, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Objective{}, err
	}
	return next, nil
}

func (s *Service) changeObjectiveStatus(ctx context.Context, input ObjectiveActionInput, status coremaestro.ObjectiveStatus, eventType string) (coremaestro.Objective, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Objective{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	next, err := transition(objective, status, s.now().UTC())
	if err != nil {
		return coremaestro.Objective{}, err
	}
	event := s.objectiveEvent(next, eventType, input.CorrelationID, "", nil)
	event.Actor = input.Actor
	if err := s.repository.UpdateObjective(ctx, next, objective.Version, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Objective{}, err
	}
	return next, nil
}

func transition(current coremaestro.Objective, nextStatus coremaestro.ObjectiveStatus, now time.Time) (coremaestro.Objective, error) {
	if !current.Status.CanTransition(nextStatus) {
		return coremaestro.Objective{}, coremaestro.ErrInvalidTransition
	}
	current.Status = nextStatus
	current.UpdatedAt = now
	current.Version++
	return current, nil
}
