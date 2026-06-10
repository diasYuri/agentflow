package daemon

import (
	"context"
	"fmt"

	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func (m *Manager) ListWorkflowDefinitions(ctx context.Context) ([]WorkflowDefinitionSummary, error) {
	if m.workflowDefs == nil {
		return nil, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.List(ctx)
}

func (m *Manager) GetWorkflowDefinition(ctx context.Context, id string) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Get(ctx, id)
}

func (m *Manager) CreateWorkflowDefinition(ctx context.Context, spec coreworkflow.WorkflowSpec) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Create(ctx, spec)
}

func (m *Manager) UpdateWorkflowDefinition(ctx context.Context, id string, spec coreworkflow.WorkflowSpec) (WorkflowDefinition, error) {
	if m.workflowDefs == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Update(ctx, id, spec)
}

func (m *Manager) DeleteWorkflowDefinition(ctx context.Context, id string) error {
	if m.workflowDefs == nil {
		return fmt.Errorf("workflow definitions are not configured")
	}
	return m.workflowDefs.Delete(ctx, id)
}
