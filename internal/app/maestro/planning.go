package maestro

import (
	"context"
	"fmt"
	"strings"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type PlanObjectiveInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	CorrelationID string
}

func (s *Service) PlanObjective(ctx context.Context, input PlanObjectiveInput) (coremaestro.Plan, error) {
	if s.planner == nil {
		return coremaestro.Plan{}, fmt.Errorf("maestro planner is required")
	}
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	if objective.Status != coremaestro.ObjectiveApproved {
		return coremaestro.Plan{}, coremaestro.ErrInvalidTransition
	}
	planning, err := transition(objective, coremaestro.ObjectivePlanning, s.now().UTC())
	if err != nil {
		return coremaestro.Plan{}, err
	}
	startedEvent := s.objectiveEvent(planning, "objective.planning_started", input.CorrelationID, "", nil)
	startedEvent.Actor = input.Actor
	if err := s.repository.UpdateObjective(ctx, planning, objective.Version, []coremaestro.EventEnvelope{startedEvent}); err != nil {
		return coremaestro.Plan{}, err
	}
	tasks, planErr := s.planner.Plan(ctx, planning)
	if planErr != nil {
		failed, err := transition(planning, coremaestro.ObjectivePlanningFailed, s.now().UTC())
		if err != nil {
			return coremaestro.Plan{}, err
		}
		failed.FailureReason = planErr.Error()
		event := s.objectiveEvent(failed, "objective.planning_failed", input.CorrelationID, "", map[string]any{"error": planErr.Error()})
		event.Actor = input.Actor
		if err := s.repository.UpdateObjective(ctx, failed, planning.Version, []coremaestro.EventEnvelope{event}); err != nil {
			return coremaestro.Plan{}, err
		}
		return coremaestro.Plan{}, fmt.Errorf("plan objective: %w", planErr)
	}
	now := s.now().UTC()
	plan := coremaestro.Plan{
		ID: s.newID(), ObjectiveID: planning.ID, Scope: planning.Scope, Actor: input.Actor, Version: 1, Status: coremaestro.PlanApproved, Tasks: tasks, CreatedAt: now, UpdatedAt: now,
	}
	if err := plan.Validate(); err != nil {
		failed, transitionErr := transition(planning, coremaestro.ObjectivePlanningFailed, s.now().UTC())
		if transitionErr != nil {
			return coremaestro.Plan{}, transitionErr
		}
		failed.FailureReason = err.Error()
		failureEvent := s.objectiveEvent(failed, "objective.planning_failed", input.CorrelationID, "", map[string]any{"error": err.Error()})
		failureEvent.Actor = input.Actor
		if saveErr := s.repository.UpdateObjective(ctx, failed, planning.Version, []coremaestro.EventEnvelope{failureEvent}); saveErr != nil {
			return coremaestro.Plan{}, saveErr
		}
		return coremaestro.Plan{}, err
	}
	planned, err := transition(planning, coremaestro.ObjectivePlanned, s.now().UTC())
	if err != nil {
		return coremaestro.Plan{}, err
	}
	planned.PlanID = plan.ID
	event := s.objectiveEvent(planned, "plan.created", input.CorrelationID, "", map[string]any{"task_count": len(plan.Tasks)})
	event.Actor = input.Actor
	if err := s.repository.SavePlan(ctx, planned, planning.Version, plan, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Plan{}, err
	}
	return plan, nil
}

func (s *Service) GetPlan(ctx context.Context, scope coreworkspace.Context, id string) (coremaestro.Plan, error) {
	if strings.TrimSpace(id) == "" {
		return coremaestro.Plan{}, fmt.Errorf("plan id is required")
	}
	return s.repository.GetPlan(ctx, scope.Normalize(), id)
}

func (s *Service) Plans(ctx context.Context, scope coreworkspace.Context, objectiveID string) ([]coremaestro.Plan, error) {
	if strings.TrimSpace(objectiveID) == "" {
		return nil, fmt.Errorf("objective id is required")
	}
	return s.repository.ListPlans(ctx, scope.Normalize(), objectiveID)
}
