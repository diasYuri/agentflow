package maestro

import (
	"context"
	"fmt"
	"strings"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type AssignInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	ObjectiveID   string
	PlanID        string
	TaskID        string
	Provider      string
	Model         string
	Capabilities  []string
	Capacity      int
	Requirements  []string
	TaskClass     string
	CorrelationID string
}

func (s *Service) Assign(ctx context.Context, input AssignInput) (coremaestro.AgentAssignment, error) {
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	if objective.Status != coremaestro.ObjectivePlanned || objective.PlanID != input.PlanID {
		return coremaestro.AgentAssignment{}, coremaestro.ErrInvalidTransition
	}
	plan, err := s.GetPlan(ctx, input.Scope, input.PlanID)
	if err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	if !planHasTask(plan, input.TaskID) {
		return coremaestro.AgentAssignment{}, fmt.Errorf("task %q is not in plan %q", input.TaskID, plan.ID)
	}
	task := planTask(plan, input.TaskID)
	if task.AssignmentID != "" {
		return s.repository.GetAssignment(ctx, objective.Scope, task.AssignmentID)
	}
	if task.Status != coremaestro.TaskReady || !dependenciesComplete(plan, task) {
		return coremaestro.AgentAssignment{}, coremaestro.ErrInvalidTransition
	}
	if strings.TrimSpace(input.Provider) == "" {
		if s.telemetry == nil {
			return coremaestro.AgentAssignment{}, fmt.Errorf("assignment provider is required when routing is not configured")
		}
		class := strings.TrimSpace(input.TaskClass)
		if class == "" {
			class = "general"
		}
		decision, err := s.telemetry.Route(ctx, coremaestro.RoutingDecision{Scope: objective.Scope, Actor: input.Actor, ObjectiveID: objective.ID, TaskID: task.ID, TaskClass: class, CorrelationID: s.correlationID(input.CorrelationID)}, s.routing)
		if err != nil {
			return coremaestro.AgentAssignment{}, fmt.Errorf("route assignment: %w", err)
		}
		if decision.Applied {
			input.Provider, input.Model = decision.Selected.Provider, decision.Selected.Model
		} else {
			input.Provider, input.Model = s.routing.Fallback.Provider, s.routing.Fallback.Model
		}
	}
	assignment := coremaestro.AgentAssignment{
		ID: s.newID(), Scope: objective.Scope, Actor: input.Actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: input.TaskID,
		Provider: strings.TrimSpace(input.Provider), Model: strings.TrimSpace(input.Model), Capabilities: input.Capabilities, Capacity: input.Capacity, Requirements: input.Requirements, Status: coremaestro.AssignmentAccepted, CreatedAt: s.now().UTC(), Version: 1,
	}
	if err := assignment.Validate(); err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	event := coremaestro.EventEnvelope{
		ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "assignment", AggregateID: assignment.ID,
		Type: "assignment.created", Scope: assignment.Scope, Actor: assignment.Actor, ObjectiveID: assignment.ObjectiveID, PlanID: assignment.PlanID,
		TaskID: assignment.TaskID, Provider: assignment.Provider, Model: assignment.Model, Version: assignment.Version, CorrelationID: s.correlationID(input.CorrelationID), OccurredAt: assignment.CreatedAt,
		Data: map[string]any{"capabilities": assignment.Capabilities},
	}
	if err := s.repository.SaveAssignment(ctx, assignment, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	for index := range plan.Tasks {
		if plan.Tasks[index].ID == input.TaskID {
			plan.Tasks[index].Owner = assignment.Provider
			plan.Tasks[index].AssignmentID = assignment.ID
			plan.Tasks[index].Status = coremaestro.TaskAssigned
			break
		}
	}
	plan.Version++
	plan.UpdatedAt = s.now().UTC()
	planEvent := s.planEvent(plan, task, "task.assigned", input.CorrelationID, map[string]any{"assignment_id": assignment.ID})
	if err := s.repository.UpdatePlan(ctx, plan, plan.Version-1, []coremaestro.EventEnvelope{planEvent}); err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	return assignment, nil
}

type EvaluateInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	OutputRef     string
	CorrelationID string
}

type CompleteObjectiveInput struct {
	Scope         coreworkspace.Context
	ObjectiveID   string
	Actor         coremaestro.Actor
	OutputRef     string
	CorrelationID string
}

func (s *Service) CompleteObjective(ctx context.Context, input CompleteObjectiveInput) (coremaestro.Objective, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Objective{}, err
	}
	if strings.TrimSpace(input.OutputRef) == "" {
		return coremaestro.Objective{}, fmt.Errorf("objective output reference is required")
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	if objective.Status != coremaestro.ObjectivePlanned {
		return coremaestro.Objective{}, coremaestro.ErrInvalidTransition
	}
	next, err := transition(objective, coremaestro.ObjectiveCompleted, s.now().UTC())
	if err != nil {
		return coremaestro.Objective{}, err
	}
	event := s.objectiveEvent(next, "objective.completed", input.CorrelationID, "", map[string]any{"output_ref": input.OutputRef})
	event.Actor = input.Actor
	plan, err := s.GetPlan(ctx, objective.Scope, objective.PlanID)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	plan.Version++
	plan.UpdatedAt = s.now().UTC()
	for index := range plan.Tasks {
		if plan.Tasks[index].Status != coremaestro.TaskCancelled {
			plan.Tasks[index].Status = coremaestro.TaskCompleted
		}
	}
	if err := s.repository.SavePlan(ctx, next, objective.Version, plan, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Objective{}, err
	}
	return next, nil
}

func (s *Service) Evaluate(ctx context.Context, input EvaluateInput) (coremaestro.Evaluation, error) {
	if s.evaluator == nil {
		return coremaestro.Evaluation{}, fmt.Errorf("maestro evaluator is required")
	}
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Evaluation{}, err
	}
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Evaluation{}, err
	}
	if objective.Status != coremaestro.ObjectivePlanned {
		return coremaestro.Evaluation{}, coremaestro.ErrInvalidTransition
	}
	if strings.TrimSpace(input.OutputRef) == "" {
		return coremaestro.Evaluation{}, fmt.Errorf("evaluation output reference is required")
	}
	evaluation, evaluationErr := s.evaluator.Evaluate(ctx, objective, strings.TrimSpace(input.OutputRef))
	if evaluationErr != nil {
		failed, err := transition(objective, coremaestro.ObjectiveEvaluationFailed, s.now().UTC())
		if err != nil {
			return coremaestro.Evaluation{}, err
		}
		failed.FailureReason = evaluationErr.Error()
		event := s.objectiveEvent(failed, "objective.evaluation_failed", input.CorrelationID, "", map[string]any{"error": evaluationErr.Error()})
		event.Actor = input.Actor
		if err := s.repository.UpdateObjective(ctx, failed, objective.Version, []coremaestro.EventEnvelope{event}); err != nil {
			return coremaestro.Evaluation{}, err
		}
		return coremaestro.Evaluation{}, fmt.Errorf("evaluate objective: %w", evaluationErr)
	}
	evaluation.ID, evaluation.Scope, evaluation.Actor = s.newID(), objective.Scope, input.Actor
	evaluation.ObjectiveID, evaluation.PlanID, evaluation.OutputRef = objective.ID, objective.PlanID, strings.TrimSpace(input.OutputRef)
	evaluation.CreatedAt, evaluation.Version = s.now().UTC(), 1
	if err := evaluation.Validate(); err != nil {
		return coremaestro.Evaluation{}, err
	}
	nextStatus := coremaestro.ObjectiveCompleted
	eventType := "objective.completed"
	if evaluation.Status != coremaestro.EvaluationPassed {
		nextStatus, eventType = coremaestro.ObjectiveEvaluationFailed, "objective.evaluation_failed"
	}
	next, err := transition(objective, nextStatus, s.now().UTC())
	if err != nil {
		return coremaestro.Evaluation{}, err
	}
	event := s.objectiveEvent(next, eventType, input.CorrelationID, "", map[string]any{"evaluation_id": evaluation.ID, "status": evaluation.Status})
	event.Actor = input.Actor
	if err := s.repository.SaveEvaluation(ctx, next, objective.Version, evaluation, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Evaluation{}, err
	}
	return evaluation, nil
}

func planHasTask(plan coremaestro.Plan, taskID string) bool {
	for _, task := range plan.Tasks {
		if task.ID == taskID {
			return true
		}
	}
	return false
}

func planTask(plan coremaestro.Plan, taskID string) coremaestro.Task {
	for _, task := range plan.Tasks {
		if task.ID == taskID {
			return task
		}
	}
	return coremaestro.Task{}
}

type RecordDecisionInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	ObjectiveID   string
	PlanID        string
	TaskID        string
	AssignmentID  string
	Rule          string
	Reason        string
	Outcome       string
	CorrelationID string
}

func (s *Service) RecordDecision(ctx context.Context, input RecordDecisionInput) (coremaestro.Decision, error) {
	objective, err := s.GetObjective(ctx, input.Scope, input.ObjectiveID)
	if err != nil {
		return coremaestro.Decision{}, err
	}
	decision := coremaestro.Decision{
		ID: s.newID(), Scope: objective.Scope, Actor: input.Actor, ObjectiveID: objective.ID, PlanID: input.PlanID, TaskID: input.TaskID,
		AssignmentID: input.AssignmentID, Rule: strings.TrimSpace(input.Rule), Reason: strings.TrimSpace(input.Reason), Outcome: strings.TrimSpace(input.Outcome), CreatedAt: s.now().UTC(), Version: 1,
	}
	if err := decision.Validate(); err != nil {
		return coremaestro.Decision{}, err
	}
	if err := s.repository.SaveDecision(ctx, decision, []coremaestro.EventEnvelope{s.decisionEvent(decision, "decision.recorded", input.CorrelationID)}); err != nil {
		return coremaestro.Decision{}, err
	}
	return decision, nil
}

func (s *Service) RecordEngineeringChange(ctx context.Context, value coremaestro.EngineeringChange, correlationID string) (coremaestro.EngineeringChange, error) {
	objective, err := s.GetObjective(ctx, value.Scope, value.ObjectiveID)
	if err != nil {
		return coremaestro.EngineeringChange{}, err
	}
	value.ID, value.Scope, value.CreatedAt, value.Version = s.newID(), objective.Scope, s.now().UTC(), 1
	if value.Status == "" {
		value.Status = coremaestro.ChangeDraft
	}
	if value.MergeDecision == "" {
		value.MergeDecision = coremaestro.MergePending
	}
	if err := value.Validate(); err != nil {
		return coremaestro.EngineeringChange{}, err
	}
	event := coremaestro.EventEnvelope{
		ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "engineering_change", AggregateID: value.ID,
		Type: "engineering_change.recorded", Scope: value.Scope, Actor: value.Actor, ObjectiveID: value.ObjectiveID, PlanID: value.PlanID,
		TaskID: value.TaskID, Version: value.Version, CorrelationID: s.correlationID(correlationID), OccurredAt: value.CreatedAt,
	}
	if err := s.repository.SaveEngineeringChange(ctx, value, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.EngineeringChange{}, err
	}
	return value, nil
}
