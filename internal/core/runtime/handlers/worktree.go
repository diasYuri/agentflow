package handlers

import (
	"context"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (e *Executor) finalizeWorktree(ctx context.Context, state *ExecutionState) (corerun.WorktreeMetadata, error) {
	return newWorktreeLifecycle(e).finalizeWorktree(ctx, state)
}

func (e *Executor) requestWorktreeResolution(ctx context.Context, state *ExecutionState, meta corerun.WorktreeMetadata, changeSet coreports.ChangeSet) (corerun.WorktreeMetadata, error) {
	return newWorktreeLifecycle(e).requestWorktreeResolution(ctx, state, meta, changeSet)
}

func (e *Executor) initialWorktreeMetadata(ctx context.Context, state *ExecutionState) corerun.WorktreeMetadata {
	return newWorktreeLifecycle(e).initialWorktreeMetadata(ctx, state)
}

func (e *Executor) cleanupWorktree(ctx context.Context, state *ExecutionState, meta *corerun.WorktreeMetadata, runStatus corerun.RunStatus) {
	newWorktreeLifecycle(e).cleanupWorktree(ctx, state, meta, runStatus)
}
