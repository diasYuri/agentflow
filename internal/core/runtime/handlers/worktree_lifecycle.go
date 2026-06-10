package handlers

import (
	"context"
	"errors"
	"fmt"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type worktreeLifecycle struct {
	executor *Executor
}

func newWorktreeLifecycle(executor *Executor) *worktreeLifecycle {
	return &worktreeLifecycle{executor: executor}
}

func (l *worktreeLifecycle) finalizeWorktree(ctx context.Context, state *ExecutionState) (corerun.WorktreeMetadata, error) {
	meta := l.initialWorktreeMetadata(ctx, state)
	provider, ok := l.executor.svc.Worktrees.Get(state.worktreeProvider)
	if !ok {
		meta.MergeStatus = corerun.WorktreeMergeFailed
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		return meta, fmt.Errorf("worktree git provider %q not available during finalize", state.worktreeProvider)
	}

	wtStatus, err := provider.Status(ctx, state.worktree)
	if err != nil {
		meta.MergeStatus = corerun.WorktreeMergeFailed
		meta.Commands = appendGitCommands(meta.Commands, wtStatus.Commands)
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		return meta, fmt.Errorf("worktree status failed: %w", err)
	}
	meta.Commands = appendGitCommands(meta.Commands, wtStatus.Commands)

	if wtStatus.Clean {
		meta.MergeStatus = corerun.WorktreeMergeNoChanges
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		return meta, nil
	}

	changeSet, err := provider.Diff(ctx, state.worktree)
	if err != nil {
		meta.MergeStatus = corerun.WorktreeMergeFailed
		meta.Commands = appendGitCommands(meta.Commands, changeSet.Commands)
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		return meta, fmt.Errorf("worktree diff failed: %w", err)
	}
	meta.Commands = appendGitCommands(meta.Commands, changeSet.Commands)
	meta.ChangedFiles = toSortedChangedFiles(changeSet.Files)

	if changeSet.Empty {
		meta.MergeStatus = corerun.WorktreeMergeNoChanges
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		return meta, nil
	}

	if err := l.executor.saveArtifact(ctx, state, "worktree/diff.patch", "text/plain", []byte(changeSet.Diff)); err != nil {
		return meta, fmt.Errorf("failed to save diff.patch: %w", err)
	}

	mergeResult, err := provider.Apply(ctx, coreports.ApplyWorktreeRequest{
		Worktree:   state.worktree,
		TargetDir:  state.destinationWorkingDir,
		BaseCommit: state.worktreeBaseCommit,
		Diff:       changeSet.Diff,
	})
	meta.Commands = appendGitCommands(meta.Commands, mergeResult.Commands)

	if err != nil {
		meta.MergeFailureCause = err.Error()
		if errors.Is(err, coreports.ErrWorktreeRecoverable) {
			meta.MergeStatus = corerun.WorktreeMergeFailed
			meta.Conflicts = toWorktreeConflicts(mergeResult.Conflicts)
			_ = l.executor.saveWorktreeStatus(ctx, state, meta)
			_ = l.executor.saveConflictsArtifact(ctx, state, meta)
			if state.plan.Workflow.Worktree.Merge.OnConflict == "agent" {
				resolved, resolveErr := l.requestWorktreeResolution(ctx, state, meta, changeSet)
				if resolveErr != nil {
					meta = resolved
					meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
					meta.AgentResolutionError = resolveErr.Error()
					_ = l.executor.saveWorktreeStatus(ctx, state, meta)
					return meta, fmt.Errorf("worktree resolution failed: %w", resolveErr)
				}
				meta = resolved
			}
			return meta, nil
		}
		if errors.Is(err, coreports.ErrWorktreeStructural) {
			meta.MergeStatus = corerun.WorktreeMergeFailed
			meta.Conflicts = toWorktreeConflicts(mergeResult.Conflicts)
			_ = l.executor.saveWorktreeStatus(ctx, state, meta)
			_ = l.executor.saveConflictsArtifact(ctx, state, meta)
			return meta, fmt.Errorf("worktree apply structural error: %w", err)
		}
		meta.MergeStatus = corerun.WorktreeMergeConflict
		meta.Conflicts = toWorktreeConflicts(mergeResult.Conflicts)
		_ = l.executor.saveWorktreeStatus(ctx, state, meta)
		_ = l.executor.saveConflictsArtifact(ctx, state, meta)

		if state.plan.Workflow.Worktree.Merge.OnConflict == "agent" {
			resolved, resolveErr := l.requestWorktreeResolution(ctx, state, meta, changeSet)
			if resolveErr != nil {
				meta = resolved
				meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
				meta.AgentResolutionError = resolveErr.Error()
				_ = l.executor.saveWorktreeStatus(ctx, state, meta)
				return meta, fmt.Errorf("worktree resolution failed: %w", resolveErr)
			}
			meta = resolved
		}
		return meta, nil
	}

	if mergeResult.Success {
		meta.MergeStatus = corerun.WorktreeMergeMerged
		meta.DestinationCommitAfter = l.executor.currentGitHead(ctx, state.destinationWorkingDir)
		_ = l.executor.saveMergeLogArtifact(ctx, state, meta)
		_ = l.executor.emitState(ctx, state, corerun.Event{Type: "worktree.merged", Data: map[string]any{
			"changed_files": len(meta.ChangedFiles),
		}})
	} else {
		meta.MergeStatus = corerun.WorktreeMergeConflict
		meta.Conflicts = toWorktreeConflicts(mergeResult.Conflicts)
		_ = l.executor.saveConflictsArtifact(ctx, state, meta)
		if state.plan.Workflow.Worktree.Merge.OnConflict == "agent" {
			resolved, resolveErr := l.requestWorktreeResolution(ctx, state, meta, changeSet)
			if resolveErr != nil {
				meta = resolved
				meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
				meta.AgentResolutionError = resolveErr.Error()
				_ = l.executor.saveWorktreeStatus(ctx, state, meta)
				return meta, fmt.Errorf("worktree resolution failed: %w", resolveErr)
			}
			meta = resolved
		}
	}

	_ = l.executor.saveWorktreeStatus(ctx, state, meta)
	return meta, nil
}

func (l *worktreeLifecycle) requestWorktreeResolution(ctx context.Context, state *ExecutionState, meta corerun.WorktreeMetadata, changeSet coreports.ChangeSet) (corerun.WorktreeMetadata, error) {
	providerName := state.worktreeAgentProvider
	if providerName == "" {
		providerName = "codex"
	}
	provider, ok := l.executor.svc.Agents.Get(providerName)
	if !ok {
		return meta, fmt.Errorf("worktree agent provider %q not available for resolution", providerName)
	}

	meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionRequested
	meta.AgentResolutionProvider = providerName
	prompt := buildConflictResolutionPrompt(state, meta, changeSet)
	beforeHead := l.executor.currentGitHead(ctx, state.destinationWorkingDir)
	_ = l.executor.emitState(ctx, state, corerun.Event{Type: "worktree.resolution_agent.requested", Data: map[string]any{
		"provider": providerName,
		"files":    len(meta.Conflicts),
	}})
	beforeStatus, beforeCommands, beforeErr := l.executor.destinationPorcelainStatus(ctx, state.destinationWorkingDir)
	meta.Commands = appendGitCommands(meta.Commands, beforeCommands)
	if beforeErr != nil {
		meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
		meta.AgentResolutionError = beforeErr.Error()
		return meta, beforeErr
	}

	_, err := provider.Run(ctx, coreports.AgentRequest{
		RunID:      state.runID,
		NodeID:     "worktree-resolution",
		Provider:   providerName,
		Prompt:     prompt,
		WorkingDir: state.destinationWorkingDir,
		Sandbox:    coreworkflow.SandboxSpec{Mode: "workspace-write"},
	})
	if err != nil {
		meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
		return meta, err
	}

	resolved, commands, validateErr := l.executor.validateDestinationAfterResolution(ctx, state.destinationWorkingDir, beforeStatus, beforeHead)
	meta.Commands = appendGitCommands(meta.Commands, commands)
	if validateErr != nil {
		meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
		meta.AgentResolutionError = validateErr.Error()
		if meta.MergeStatus == "" {
			meta.MergeStatus = corerun.WorktreeMergeFailed
		}
		return meta, validateErr
	}
	if resolved {
		meta.MergeStatus = corerun.WorktreeMergeMerged
		meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionResolved
		meta.Conflicts = nil
		meta.DestinationCommitAfter = l.executor.currentGitHead(ctx, state.destinationWorkingDir)
		_ = l.executor.saveMergeLogArtifact(ctx, state, meta)
		_ = l.executor.emitState(ctx, state, corerun.Event{Type: "worktree.merged", Data: map[string]any{
			"changed_files": len(meta.ChangedFiles),
			"resolved_by":   providerName,
		}})
	} else {
		meta.AgentResolutionStatus = corerun.WorktreeAgentResolutionFailed
		meta.AgentResolutionError = "agent finished without leaving changes in destination"
	}
	return meta, nil
}

func (l *worktreeLifecycle) initialWorktreeMetadata(ctx context.Context, state *ExecutionState) corerun.WorktreeMetadata {
	meta := corerun.WorktreeMetadata{
		Enabled:                 true,
		Provider:                state.worktreeAgentProvider,
		GitProvider:             state.worktreeProvider,
		Name:                    state.worktree.Name,
		BaseCommit:              state.worktreeBaseCommit,
		DestinationCommitBefore: l.executor.currentGitHead(ctx, state.destinationWorkingDir),
		WorktreePath:            state.worktreePath,
		Destination:             state.destinationWorkingDir,
		AgentResolutionStatus:   corerun.WorktreeAgentResolutionNotAttempted,
	}
	if meta.Name == "" {
		meta.Name = state.plan.Workflow.Name
	}
	return meta
}

func (l *worktreeLifecycle) cleanupWorktree(ctx context.Context, state *ExecutionState, meta *corerun.WorktreeMetadata, runStatus corerun.RunStatus) {
	provider, ok := l.executor.svc.Worktrees.Get(state.worktreeProvider)
	if !ok {
		return
	}

	shouldRemove := false
	switch runStatus {
	case corerun.RunSuccess:
		if state.plan.Workflow.Worktree.Cleanup.OnSuccess != nil && *state.plan.Workflow.Worktree.Cleanup.OnSuccess {
			shouldRemove = true
		}
		if meta.MergeStatus == corerun.WorktreeMergeNoChanges && state.plan.Workflow.Worktree.Cleanup.OnSuccess != nil && *state.plan.Workflow.Worktree.Cleanup.OnSuccess {
			shouldRemove = true
		}
	case corerun.RunFailed, corerun.RunCancelled:
		if state.plan.Workflow.Worktree.Cleanup.OnFailure == "cleanup" {
			shouldRemove = true
		}
	case corerun.RunPaused, corerun.RunWaitingApproval:
		shouldRemove = false
	}

	if shouldRemove {
		if runStatus == corerun.RunSuccess && (meta.MergeStatus == corerun.WorktreeMergeConflict || meta.MergeStatus == corerun.WorktreeMergeFailed) {
			meta.CleanupStatus = corerun.WorktreeCleanupKept
			return
		}
		res, _ := provider.Cleanup(ctx, coreports.CleanupWorktreeRequest{Worktree: state.worktree})
		if res.Removed {
			meta.CleanupStatus = corerun.WorktreeCleanupRemoved
		} else {
			meta.CleanupStatus = corerun.WorktreeCleanupKept
		}
	} else {
		meta.CleanupStatus = corerun.WorktreeCleanupKept
	}
}
