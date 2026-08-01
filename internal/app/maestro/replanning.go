package maestro

import (
	"context"
	"fmt"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type RevisePlanInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	Tasks         []coremaestro.Task
	CorrelationID string
}

func (s *Service) RevisePlan(ctx context.Context, input RevisePlanInput) (coremaestro.Plan, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	if objective.Status != coremaestro.ObjectivePaused || objective.PlanID == "" {
		return coremaestro.Plan{}, coremaestro.ErrInvalidTransition
	}
	previous, err := s.GetPlan(ctx, objective.Scope, objective.PlanID)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	previous.Status, previous.Version, previous.UpdatedAt = coremaestro.PlanSuperseded, previous.Version+1, s.now().UTC()
	if err := s.repository.UpdatePlan(ctx, previous, previous.Version-1, []coremaestro.EventEnvelope{s.planEvent(previous, coremaestro.Task{}, "plan.superseded", input.CorrelationID, nil)}); err != nil {
		return coremaestro.Plan{}, err
	}
	now := s.now().UTC()
	plan := coremaestro.Plan{ID: s.newID(), ObjectiveID: objective.ID, Scope: objective.Scope, Actor: input.Actor, Version: previous.Version + 1, Status: coremaestro.PlanDraft, Tasks: input.Tasks, CreatedAt: now, UpdatedAt: now}
	if err := plan.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	objective.PlanID, objective.Version, objective.UpdatedAt = plan.ID, objective.Version+1, now
	event := s.objectiveEvent(objective, "plan.revised", input.CorrelationID, "", map[string]any{"previous_plan_id": previous.ID, "plan_id": plan.ID})
	event.Actor = input.Actor
	if err := s.repository.SavePlan(ctx, objective, objective.Version-1, plan, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Plan{}, err
	}
	return plan, nil
}

type ApprovePlanInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	PlanID        string
	Actor         coremaestro.Actor
	CorrelationID string
}

func (s *Service) ApprovePlan(ctx context.Context, input ApprovePlanInput) (coremaestro.Plan, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	if objective.Status != coremaestro.ObjectivePaused || objective.PlanID != input.PlanID {
		return coremaestro.Plan{}, coremaestro.ErrInvalidTransition
	}
	plan, err := s.GetPlan(ctx, objective.Scope, input.PlanID)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	if plan.Status != coremaestro.PlanDraft {
		return coremaestro.Plan{}, coremaestro.ErrInvalidTransition
	}
	plan.Status, plan.Version, plan.UpdatedAt = coremaestro.PlanApproved, plan.Version+1, s.now().UTC()
	if err := s.repository.UpdatePlan(ctx, plan, plan.Version-1, []coremaestro.EventEnvelope{s.planEvent(plan, coremaestro.Task{}, "plan.approved", input.CorrelationID, nil)}); err != nil {
		return coremaestro.Plan{}, err
	}
	objective, err = transition(objective, coremaestro.ObjectivePlanned, s.now().UTC())
	if err != nil {
		return coremaestro.Plan{}, err
	}
	event := s.objectiveEvent(objective, "objective.resumed", input.CorrelationID, "", map[string]any{"plan_id": plan.ID})
	event.Actor = input.Actor
	if err := s.repository.UpdateObjective(ctx, objective, objective.Version-1, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Plan{}, fmt.Errorf("resume revised plan: %w", err)
	}
	return plan, nil
}
