package maestro

import (
	"fmt"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ObjectiveStatus string

const (
	ObjectivePendingApproval  ObjectiveStatus = "pending_approval"
	ObjectiveApproved         ObjectiveStatus = "approved"
	ObjectivePlanning         ObjectiveStatus = "planning"
	ObjectivePlanned          ObjectiveStatus = "planned"
	ObjectivePaused           ObjectiveStatus = "paused"
	ObjectiveCancelled        ObjectiveStatus = "cancelled"
	ObjectiveCompleted        ObjectiveStatus = "completed"
	ObjectivePlanningFailed   ObjectiveStatus = "planning_failed"
	ObjectiveEvaluationFailed ObjectiveStatus = "evaluation_failed"
)

func (s ObjectiveStatus) Terminal() bool {
	return s == ObjectiveCancelled || s == ObjectiveCompleted || s == ObjectivePlanningFailed || s == ObjectiveEvaluationFailed
}

func (s ObjectiveStatus) CanTransition(next ObjectiveStatus) bool {
	switch s {
	case ObjectivePendingApproval:
		return next == ObjectiveApproved || next == ObjectiveCancelled
	case ObjectiveApproved:
		return next == ObjectivePlanning || next == ObjectivePaused || next == ObjectiveCancelled
	case ObjectivePlanning:
		return next == ObjectivePlanned || next == ObjectivePlanningFailed || next == ObjectiveCancelled
	case ObjectivePlanned:
		return next == ObjectivePaused || next == ObjectiveCancelled || next == ObjectiveCompleted || next == ObjectiveEvaluationFailed
	case ObjectivePaused:
		return next == ObjectiveApproved || next == ObjectivePlanned || next == ObjectiveCancelled
	default:
		return false
	}
}

type Objective struct {
	ID            string                `json:"id"`
	Scope         coreworkspace.Context `json:"scope"`
	Actor         Actor                 `json:"actor"`
	Intent        string                `json:"intent"`
	Status        ObjectiveStatus       `json:"status"`
	Policy        PolicyContext         `json:"policy,omitempty"`
	PlanID        string                `json:"plan_id,omitempty"`
	FailureReason string                `json:"failure_reason,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	Version       int64                 `json:"version"`
}

func (o Objective) Validate() error {
	if strings.TrimSpace(o.ID) == "" {
		return fmt.Errorf("objective id is required")
	}
	if err := o.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid objective scope: %w", err)
	}
	if err := o.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(o.Intent) == "" {
		return fmt.Errorf("objective intent is required")
	}
	if !knownObjectiveStatus(o.Status) {
		return fmt.Errorf("unsupported objective status %q", o.Status)
	}
	if o.Version <= 0 {
		return fmt.Errorf("objective version must be positive")
	}
	return nil
}

func knownObjectiveStatus(status ObjectiveStatus) bool {
	switch status {
	case ObjectivePendingApproval, ObjectiveApproved, ObjectivePlanning, ObjectivePlanned, ObjectivePaused, ObjectiveCancelled, ObjectiveCompleted, ObjectivePlanningFailed, ObjectiveEvaluationFailed:
		return true
	default:
		return false
	}
}

type PlanStatus string

const (
	PlanDraft      PlanStatus = "draft"
	PlanApproved   PlanStatus = "approved"
	PlanSuperseded PlanStatus = "superseded"
)

type TaskStatus string

const (
	TaskPending   TaskStatus = "pending"
	TaskReady     TaskStatus = "ready"
	TaskAssigned  TaskStatus = "assigned"
	TaskRunning   TaskStatus = "running"
	TaskBlocked   TaskStatus = "blocked"
	TaskFailed    TaskStatus = "failed"
	TaskCompleted TaskStatus = "completed"
	TaskCancelled TaskStatus = "cancelled"
)

func (s TaskStatus) Terminal() bool {
	return s == TaskBlocked || s == TaskFailed || s == TaskCompleted || s == TaskCancelled
}

type TaskStrategy string

const (
	TaskStrategyWorkflow TaskStrategy = "workflow"
	TaskStrategyAgent    TaskStrategy = "agent"
	TaskStrategySubagent TaskStrategy = "subagent"
)

type Plan struct {
	ID          string                `json:"id"`
	ObjectiveID string                `json:"objective_id"`
	Scope       coreworkspace.Context `json:"scope"`
	Actor       Actor                 `json:"actor"`
	Version     int64                 `json:"version"`
	Status      PlanStatus            `json:"status"`
	Tasks       []Task                `json:"tasks"`
	CreatedAt   time.Time             `json:"created_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
}

type Task struct {
	ID              string       `json:"id"`
	ParentTaskID    string       `json:"parent_task_id,omitempty"`
	Title           string       `json:"title"`
	Description     string       `json:"description,omitempty"`
	InputRef        string       `json:"input_ref,omitempty"`
	ExpectedOutput  string       `json:"expected_output,omitempty"`
	TargetRef       string       `json:"target_ref,omitempty"`
	WorkingDir      string       `json:"working_dir,omitempty"`
	Dependencies    []string     `json:"dependencies,omitempty"`
	Priority        int          `json:"priority,omitempty"`
	Strategy        TaskStrategy `json:"strategy,omitempty"`
	Owner           string       `json:"owner,omitempty"`
	AssignmentID    string       `json:"assignment_id,omitempty"`
	ExecutionID     string       `json:"execution_id,omitempty"`
	SessionID       string       `json:"session_id,omitempty"`
	ParentSessionID string       `json:"parent_session_id,omitempty"`
	Status          TaskStatus   `json:"status"`
}

func (p Plan) Validate() error {
	if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.ObjectiveID) == "" {
		return fmt.Errorf("plan id and objective id are required")
	}
	if err := p.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid plan scope: %w", err)
	}
	if err := p.Actor.Validate(); err != nil {
		return err
	}
	if p.Version <= 0 {
		return fmt.Errorf("plan version must be positive")
	}
	if p.Status != PlanDraft && p.Status != PlanApproved && p.Status != PlanSuperseded {
		return fmt.Errorf("unsupported plan status %q", p.Status)
	}
	return validateTasks(p.Tasks)
}

func validateTasks(tasks []Task) error {
	seen := make(map[string]struct{}, len(tasks))
	for _, task := range tasks {
		if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.Title) == "" {
			return fmt.Errorf("task id and title are required")
		}
		if _, ok := seen[task.ID]; ok {
			return fmt.Errorf("duplicate task id %q", task.ID)
		}
		seen[task.ID] = struct{}{}
		if task.Status != TaskPending && task.Status != TaskReady && task.Status != TaskAssigned && task.Status != TaskRunning && task.Status != TaskBlocked && task.Status != TaskFailed && task.Status != TaskCompleted && task.Status != TaskCancelled {
			return fmt.Errorf("unsupported task status %q", task.Status)
		}
		if task.Strategy != "" && task.Strategy != TaskStrategyWorkflow && task.Strategy != TaskStrategyAgent && task.Strategy != TaskStrategySubagent {
			return fmt.Errorf("unsupported task strategy %q", task.Strategy)
		}
		if task.Strategy == TaskStrategySubagent && strings.TrimSpace(task.ParentSessionID) == "" {
			return fmt.Errorf("subagent task %q requires a parent session", task.ID)
		}
		if task.AssignmentID != "" && strings.TrimSpace(task.Owner) == "" {
			return fmt.Errorf("task %q assignment requires an owner", task.ID)
		}
	}
	for _, task := range tasks {
		dependencies := map[string]struct{}{}
		if task.ParentTaskID != "" {
			if task.ParentTaskID == task.ID {
				return fmt.Errorf("task %q cannot be its own parent", task.ID)
			}
			if _, ok := seen[task.ParentTaskID]; !ok {
				return fmt.Errorf("task %q has unknown parent %q", task.ID, task.ParentTaskID)
			}
		}
		for _, dependency := range task.Dependencies {
			if dependency == task.ID {
				return fmt.Errorf("task %q cannot depend on itself", task.ID)
			}
			if _, ok := seen[dependency]; !ok {
				return fmt.Errorf("task %q depends on unknown task %q", task.ID, dependency)
			}
			if _, duplicate := dependencies[dependency]; duplicate {
				return fmt.Errorf("task %q has duplicate dependency %q", task.ID, dependency)
			}
			dependencies[dependency] = struct{}{}
		}
	}
	return validateAcyclicTasks(tasks)
}

func validateAcyclicTasks(tasks []Task) error {
	byID := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		byID[task.ID] = task
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var walk func(string) error
	walk = func(id string) error {
		if visiting[id] {
			return fmt.Errorf("task dependencies contain a cycle at %q", id)
		}
		if visited[id] {
			return nil
		}
		visiting[id] = true
		for _, dependency := range byID[id].Dependencies {
			if err := walk(dependency); err != nil {
				return err
			}
		}
		visiting[id] = false
		visited[id] = true
		return nil
	}
	for _, task := range tasks {
		if err := walk(task.ID); err != nil {
			return err
		}
	}
	return nil
}
