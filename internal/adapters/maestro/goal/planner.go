package goal

import (
	"context"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
)

type LegacyPlanner struct{}

func (LegacyPlanner) Plan(context.Context, coremaestro.Objective) ([]coremaestro.Task, error) {
	return []coremaestro.Task{{ID: "generate-workflow", Title: "Generate workflow", ExpectedOutput: "workflow run", Strategy: coremaestro.TaskStrategyWorkflow, Status: coremaestro.TaskReady}}, nil
}
