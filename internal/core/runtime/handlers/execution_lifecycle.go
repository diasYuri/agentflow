package handlers

import (
	"context"
	"errors"
	"path/filepath"

	"golang.org/x/sync/semaphore"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func (e *Executor) resume(ctx context.Context, req ExecutionRequest) (Result, error) {
	checkpoint, err := e.svc.Runs.LoadCheckpoint(ctx, req.ResumeRunID)
	if err != nil {
		return Result{}, err
	}
	plan, err := coreworkflow.BuildPlan(checkpoint.Workflow)
	if err != nil {
		return Result{}, err
	}
	secrets, err := loadSecrets(checkpoint.Workflow)
	if err != nil {
		return Result{}, err
	}
	tag := req.Tag
	if tag == "" {
		tag = checkpoint.Tag
	}
	handle, err := e.svc.Runs.CreateRun(ctx, corerun.RunMetadata{
		RunID: checkpoint.RunID, Workflow: checkpoint.Workflow.Name, WorkflowPath: checkpoint.WorkflowPath, StartedAt: checkpoint.StartedAt, Tag: tag, Workspace: checkpoint.Workspace.Normalize(),
	})
	if err != nil {
		return Result{}, err
	}
	if opener, ok := e.svc.Events.(interface{ Open(string) error }); ok {
		if err := opener.Open(filepath.Join(handle.Dir, "events.jsonl")); err != nil {
			return Result{}, err
		}
	}
	state := newExecutionState(checkpoint.RunID, plan, checkpoint.Inputs, secrets, corerun.NewSecretMasker(secrets), checkpoint.StartedAt)
	state.workspace = checkpoint.Workspace.Normalize()
	state.baseWorkingDir = req.WorkingDir
	state.workflowPath = checkpoint.WorkflowPath
	state.pause = req.Pause
	state.tag = tag
	state.onProviderDeath = e.svc.OnProviderDeath
	state.onProviderSuccess = e.svc.OnProviderSuccess
	state.restoreMetrics(checkpoint.Metrics)
	state.agentSessionsMu.Lock()
	for key, session := range checkpoint.AgentSessions {
		session.Metadata = nil
		state.agentSessions[key] = session
	}
	state.agentSessionsMu.Unlock()
	if checkpoint.Workflow.Worktree.Enabled {
		if err := e.restoreWorktree(ctx, state, checkpoint); err != nil {
			return Result{}, err
		}
	}
	for id, result := range checkpoint.Nodes {
		state.set(id, result)
	}
	globalLimit := plan.Workflow.Execution.MaxConcurrency
	if globalLimit <= 0 {
		globalLimit = 1
	}
	state.global = semaphore.NewWeighted(int64(globalLimit))
	startCursor := checkpoint.Cursor
	if checkpoint.RetryNodeID != "" {
		for i, nodeID := range plan.Order {
			if nodeID == checkpoint.RetryNodeID {
				startCursor = i
				break
			}
		}
		delete(state.results, checkpoint.RetryNodeID)
		delete(state.nodes, checkpoint.RetryNodeID)
	}
	resumeData := map[string]any{"cursor": startCursor, "retry_node_id": checkpoint.RetryNodeID, "reason": checkpoint.Reason}
	if state.worktreeEnabled {
		resumeData["worktree_path"] = state.worktreePath
		resumeData["worktree_provider"] = state.worktreeAgentProvider
		resumeData["worktree_git_provider"] = state.worktreeProvider
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.resumed", Data: resumeData})
	if err := e.saveCheckpoint(ctx, state, true, startCursor, "", ""); err != nil {
		return Result{}, err
	}
	if err := e.executeNodes(ctx, state, plan, startCursor); err != nil {
		if errors.Is(err, context.Canceled) {
			return e.finish(ctx, plan, state, corerun.RunCancelled, err)
		}
		if errors.Is(err, errRunPaused) {
			return e.finish(ctx, plan, state, corerun.RunPaused, nil)
		}
		if errors.Is(err, errRunWaitingApproval) {
			return e.finish(ctx, plan, state, corerun.RunWaitingApproval, nil)
		}
		return e.finish(ctx, plan, state, corerun.RunFailed, err)
	}
	return e.finish(ctx, plan, state, corerun.RunSuccess, nil)
}
