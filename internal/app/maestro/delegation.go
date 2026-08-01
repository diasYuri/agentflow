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

type DelegationService struct {
	repository ports.MaestroRepository
	delegator  ports.MaestroTaskDelegator
	newID      IDGenerator
	now        Clock
}

func NewDelegationService(repository ports.MaestroRepository, delegator ports.MaestroTaskDelegator, newID IDGenerator, now Clock) (*DelegationService, error) {
	if repository == nil || delegator == nil || newID == nil {
		return nil, fmt.Errorf("maestro repository, task delegator, and id generator are required")
	}
	if now == nil {
		now = time.Now
	}
	return &DelegationService{repository: repository, delegator: delegator, newID: newID, now: now}, nil
}

type DelegateTaskInput struct {
	Scope         coreworkspace.Context
	PlanID        string
	TaskID        string
	Actor         coremaestro.Actor
	CorrelationID string
}

type SchedulePlanInput struct {
	Scope         coreworkspace.Context
	PlanID        string
	Actor         coremaestro.Actor
	CorrelationID string
}

func (s *DelegationService) ScheduleReady(ctx context.Context, input SchedulePlanInput) ([]coremaestro.Task, error) {
	if err := input.Actor.Validate(); err != nil {
		return nil, err
	}
	plan, err := s.repository.GetPlan(ctx, input.Scope.Normalize(), strings.TrimSpace(input.PlanID))
	if err != nil {
		return nil, err
	}
	delegated := []coremaestro.Task{}
	for _, task := range plan.Tasks {
		if task.Status != coremaestro.TaskAssigned || !dependenciesComplete(plan, task) {
			continue
		}
		value, err := s.DelegateTask(ctx, DelegateTaskInput{Scope: plan.Scope, PlanID: plan.ID, TaskID: task.ID, Actor: input.Actor, CorrelationID: input.CorrelationID})
		if err != nil {
			return delegated, err
		}
		delegated = append(delegated, value)
		plan, err = s.repository.GetPlan(ctx, input.Scope.Normalize(), plan.ID)
		if err != nil {
			return delegated, err
		}
	}
	return delegated, nil
}

func (s *DelegationService) DelegateTask(ctx context.Context, input DelegateTaskInput) (coremaestro.Task, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Task{}, err
	}
	plan, err := s.repository.GetPlan(ctx, input.Scope.Normalize(), strings.TrimSpace(input.PlanID))
	if err != nil {
		return coremaestro.Task{}, err
	}
	index := taskIndex(plan, input.TaskID)
	if index < 0 {
		return coremaestro.Task{}, coremaestro.ErrNotFound
	}
	task := plan.Tasks[index]
	if task.Status == coremaestro.TaskRunning && (task.ExecutionID != "" || task.SessionID != "") {
		return task, nil
	}
	if task.Status != coremaestro.TaskAssigned || task.AssignmentID == "" || !dependenciesComplete(plan, task) {
		return coremaestro.Task{}, coremaestro.ErrInvalidTransition
	}
	assignment, err := s.repository.GetAssignment(ctx, plan.Scope, task.AssignmentID)
	if err != nil {
		return coremaestro.Task{}, err
	}
	if assignment.Status != coremaestro.AssignmentAccepted || assignment.TaskID != task.ID {
		return coremaestro.Task{}, coremaestro.ErrInvalidTransition
	}
	link, err := s.delegator.Delegate(ctx, task, assignment)
	if err != nil {
		return s.failTask(ctx, plan, index, input, err)
	}
	if err := link.Validate(); err != nil {
		return coremaestro.Task{}, err
	}
	task.Status, task.ExecutionID, task.SessionID = coremaestro.TaskRunning, link.ExecutionID, link.SessionID
	plan.Tasks[index], plan.Version, plan.UpdatedAt = task, plan.Version+1, s.now().UTC()
	event := s.taskEvent(plan, task, input.Actor, "task.delegated", input.CorrelationID, map[string]any{"assignment_id": assignment.ID, "execution_id": link.ExecutionID, "session_id": link.SessionID})
	if err := s.repository.UpdatePlan(ctx, plan, plan.Version-1, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Task{}, err
	}
	assignment.ExecutionID, assignment.SessionID, assignment.Version = link.ExecutionID, link.SessionID, assignment.Version+1
	assignmentEvent := s.assignmentEvent(assignment, input.Actor, "assignment.delegated", input.CorrelationID)
	if err := s.repository.UpdateAssignment(ctx, assignment, assignment.Version-1, []coremaestro.EventEnvelope{assignmentEvent}); err != nil {
		return coremaestro.Task{}, err
	}
	return task, nil
}

type CompleteTaskInput struct {
	Scope         coreworkspace.Context
	PlanID        string
	TaskID        string
	Actor         coremaestro.Actor
	Succeeded     bool
	CorrelationID string
}

func (s *DelegationService) CompleteTask(ctx context.Context, input CompleteTaskInput) (coremaestro.Plan, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	plan, err := s.repository.GetPlan(ctx, input.Scope.Normalize(), strings.TrimSpace(input.PlanID))
	if err != nil {
		return coremaestro.Plan{}, err
	}
	index := taskIndex(plan, input.TaskID)
	if index < 0 || plan.Tasks[index].Status != coremaestro.TaskRunning {
		return coremaestro.Plan{}, coremaestro.ErrInvalidTransition
	}
	if input.Succeeded {
		plan.Tasks[index].Status = coremaestro.TaskCompleted
		refreshReadyTasks(&plan)
	} else {
		plan.Tasks[index].Status = coremaestro.TaskFailed
		blockDependents(&plan, plan.Tasks[index].ID)
	}
	plan.Version, plan.UpdatedAt = plan.Version+1, s.now().UTC()
	eventType := "task.completed"
	if !input.Succeeded {
		eventType = "task.failed"
	}
	event := s.taskEvent(plan, plan.Tasks[index], input.Actor, eventType, input.CorrelationID, nil)
	if err := s.repository.UpdatePlan(ctx, plan, plan.Version-1, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Plan{}, err
	}
	return plan, nil
}

func (s *DelegationService) CancelPlan(ctx context.Context, scope coreworkspace.Context, planID string, actor coremaestro.Actor, correlationID string) (coremaestro.Plan, error) {
	if err := actor.Validate(); err != nil {
		return coremaestro.Plan{}, err
	}
	plan, err := s.repository.GetPlan(ctx, scope.Normalize(), strings.TrimSpace(planID))
	if err != nil {
		return coremaestro.Plan{}, err
	}
	for index := range plan.Tasks {
		task := &plan.Tasks[index]
		if task.Status == coremaestro.TaskRunning {
			assignment, err := s.repository.GetAssignment(ctx, plan.Scope, task.AssignmentID)
			if err != nil {
				return coremaestro.Plan{}, err
			}
			if err := s.delegator.Cancel(ctx, *task, assignment, coremaestro.DelegationReference{ExecutionID: task.ExecutionID, SessionID: task.SessionID}); err != nil {
				return coremaestro.Plan{}, err
			}
		}
		if !task.Status.Terminal() {
			task.Status = coremaestro.TaskCancelled
		}
	}
	plan.Version, plan.UpdatedAt = plan.Version+1, s.now().UTC()
	event := s.taskEvent(plan, coremaestro.Task{}, actor, "plan.cancelled", correlationID, nil)
	if err := s.repository.UpdatePlan(ctx, plan, plan.Version-1, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Plan{}, err
	}
	return plan, nil
}

func (s *DelegationService) failTask(ctx context.Context, plan coremaestro.Plan, index int, input DelegateTaskInput, cause error) (coremaestro.Task, error) {
	plan.Tasks[index].Status = coremaestro.TaskFailed
	blockDependents(&plan, plan.Tasks[index].ID)
	plan.Version, plan.UpdatedAt = plan.Version+1, s.now().UTC()
	event := s.taskEvent(plan, plan.Tasks[index], input.Actor, "task.delegation_failed", input.CorrelationID, map[string]any{"error": cause.Error()})
	if err := s.repository.UpdatePlan(context.WithoutCancel(ctx), plan, plan.Version-1, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.Task{}, err
	}
	return coremaestro.Task{}, cause
}

func taskIndex(plan coremaestro.Plan, taskID string) int {
	for index, task := range plan.Tasks {
		if task.ID == taskID {
			return index
		}
	}
	return -1
}

func dependenciesComplete(plan coremaestro.Plan, task coremaestro.Task) bool {
	for _, dependencyID := range task.Dependencies {
		index := taskIndex(plan, dependencyID)
		if index < 0 || plan.Tasks[index].Status != coremaestro.TaskCompleted {
			return false
		}
	}
	return true
}

func refreshReadyTasks(plan *coremaestro.Plan) {
	for index, task := range plan.Tasks {
		if task.Status == coremaestro.TaskPending && dependenciesComplete(*plan, task) {
			plan.Tasks[index].Status = coremaestro.TaskReady
		}
	}
}

func blockDependents(plan *coremaestro.Plan, failedID string) {
	for index, task := range plan.Tasks {
		if task.Status.Terminal() {
			continue
		}
		for _, dependencyID := range task.Dependencies {
			if dependencyID == failedID {
				plan.Tasks[index].Status = coremaestro.TaskBlocked
				blockDependents(plan, task.ID)
				break
			}
		}
	}
}

func (s *DelegationService) taskEvent(plan coremaestro.Plan, task coremaestro.Task, actor coremaestro.Actor, eventType, correlationID string, data map[string]any) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "plan", AggregateID: plan.ID, Type: eventType, Scope: plan.Scope, Actor: actor, ObjectiveID: plan.ObjectiveID, PlanID: plan.ID, TaskID: task.ID, Version: plan.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: s.now().UTC(), Data: data}
}

func (s *DelegationService) assignmentEvent(assignment coremaestro.AgentAssignment, actor coremaestro.Actor, eventType, correlationID string) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "assignment", AggregateID: assignment.ID, Type: eventType, Scope: assignment.Scope, Actor: actor, ObjectiveID: assignment.ObjectiveID, PlanID: assignment.PlanID, TaskID: assignment.TaskID, Provider: assignment.Provider, Model: assignment.Model, Version: assignment.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: s.now().UTC()}
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}
