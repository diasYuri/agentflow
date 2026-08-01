package daemon

import (
	"context"
	"fmt"
	"sync"
	"time"

	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const workflowExecutionLeaseTTL = 10 * time.Minute

type workflowExecutionBinding struct {
	service *executionapp.Service
	attempt coreexecution.Attempt
	lease   coreexecution.Lease
	scope   coreworkspace.Context
	mu      sync.Mutex
}

func (b *workflowExecutionBinding) currentLease() coreexecution.Lease {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lease
}

func (b *workflowExecutionBinding) renew(ctx context.Context) error {
	lease := b.currentLease()
	renewed, err := b.service.Renew(ctx, lease, workflowExecutionLeaseTTL)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.lease = renewed
	b.mu.Unlock()
	return nil
}

func (m *Manager) createWorkflowExecution(run *WorkflowRun) error {
	if m.executions == nil {
		return nil
	}
	executionID := workflowExecutionID(*run)
	_, err := m.executions.Enqueue(context.Background(), coreexecution.Execution{
		ID:          executionID,
		Workspace:   coreworkspaceContext(*run),
		TargetKind:  coreexecution.TargetWorkflow,
		RunID:       run.ID,
		Priority:    run.Priority,
		Environment: workflowExecutionEnvironment(*run),
	})
	return err
}

func (m *Manager) startWorkflowExecutionAttempt(run *WorkflowRun) (*workflowExecutionBinding, error) {
	if m.executions == nil {
		return nil, nil
	}
	executionID := workflowExecutionID(*run)
	current, err := m.executions.Get(context.Background(), coreworkspaceContext(*run), executionID)
	if err == coreexecution.ErrNotFound {
		if err := m.createWorkflowExecution(run); err != nil {
			return nil, fmt.Errorf("create workflow execution: %w", err)
		}
		current, err = m.executions.Get(context.Background(), coreworkspaceContext(*run), executionID)
	}
	if err != nil {
		return nil, fmt.Errorf("read workflow execution: %w", err)
	}
	if current.Status == coreexecution.StatusPaused {
		if err := m.executions.Resume(context.Background(), coreworkspaceContext(*run), executionID); err != nil {
			return nil, fmt.Errorf("resume workflow execution: %w", err)
		}
	} else if current.Status.Terminal() {
		executionID = fmt.Sprintf("%s-rerun-%d", run.ID, time.Now().UnixNano())
		setWorkflowExecutionID(run, executionID)
		if err := m.createWorkflowExecution(run); err != nil {
			return nil, fmt.Errorf("create rerun execution: %w", err)
		}
	}
	lease, err := m.executions.ClaimWithCapacity(context.Background(), executionID, "agentflowd", workflowExecutionLeaseTTL, coreexecution.Capacity{
		Workspace: m.cfg.MaxConcurrentExecutionsPerWorkspace,
		Project:   m.cfg.MaxConcurrentExecutionsPerProject,
	})
	if err != nil {
		return nil, fmt.Errorf("claim workflow execution: %w", err)
	}
	attempt, err := m.executions.StartAttempt(context.Background(), executionID, "workflow", "", workflowExecutionEnvironment(*run), lease)
	if err != nil {
		return nil, fmt.Errorf("start workflow execution attempt: %w", err)
	}
	return &workflowExecutionBinding{service: m.executions, attempt: attempt, lease: lease, scope: coreworkspaceContext(*run)}, nil
}

func workflowExecutionEnvironment(run WorkflowRun) coreexecution.ExecutionEnvironment {
	workingDir := run.RunDir
	if run.Request != nil && run.Request.WorkingDir != "" {
		workingDir = run.Request.WorkingDir
	}
	return coreexecution.ExecutionEnvironment{WorkingDir: workingDir}
}

func coreworkspaceContext(run WorkflowRun) coreworkspace.Context {
	return coreworkspace.Context{
		WorkspaceID: coreworkspace.WorkspaceID(run.WorkspaceID),
		ProjectID:   coreworkspace.ProjectID(run.ProjectID),
		ProjectName: run.ProjectName,
		Root:        workflowExecutionEnvironment(run).WorkingDir,
	}.Normalize()
}

func workflowExecutionID(run WorkflowRun) string {
	if run.Request != nil && run.Request.ExecutionID != "" {
		return run.Request.ExecutionID
	}
	return run.ID
}

func setWorkflowExecutionID(run *WorkflowRun, executionID string) {
	if run.Request != nil {
		run.Request.ExecutionID = executionID
	}
}
