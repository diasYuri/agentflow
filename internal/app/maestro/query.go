package maestro

import (
	"context"
	"fmt"
	"strings"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Service) GetTask(ctx context.Context, scope coreworkspace.Context, planID, taskID string) (coremaestro.Task, error) {
	plan, err := s.GetPlan(ctx, scope, planID)
	if err != nil {
		return coremaestro.Task{}, err
	}
	for _, task := range plan.Tasks {
		if task.ID == taskID {
			return task, nil
		}
	}
	return coremaestro.Task{}, coremaestro.ErrNotFound
}

func (s *Service) GetAssignment(ctx context.Context, scope coreworkspace.Context, id string) (coremaestro.AgentAssignment, error) {
	if strings.TrimSpace(id) == "" {
		return coremaestro.AgentAssignment{}, fmt.Errorf("assignment id is required")
	}
	return s.repository.GetAssignment(ctx, scope.Normalize(), id)
}

func (s *Service) GetEngineeringChange(ctx context.Context, scope coreworkspace.Context, id string) (coremaestro.EngineeringChange, error) {
	if strings.TrimSpace(id) == "" {
		return coremaestro.EngineeringChange{}, fmt.Errorf("engineering change id is required")
	}
	return s.repository.GetEngineeringChange(ctx, scope.Normalize(), id)
}
