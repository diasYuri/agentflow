package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func (e *Executor) setupWorktree(ctx context.Context, state *ExecutionState, plan coreworkflow.ExecutionPlan, destinationDir string) error {
	if !plan.Workflow.Worktree.Enabled {
		return nil
	}
	if e.svc.Worktrees == nil {
		return fmt.Errorf("worktree enabled but no worktree registry configured")
	}
	agentProviderName := plan.Workflow.Worktree.Provider
	if agentProviderName == "" {
		agentProviderName = "codex"
	}
	providerName := internalGitWorktreeProvider
	provider, ok := e.svc.Worktrees.Get(providerName)
	if !ok {
		return fmt.Errorf("worktree git provider %q not available", providerName)
	}
	state.worktreeEnabled = true
	state.worktreeProvider = providerName
	state.worktreeAgentProvider = agentProviderName

	baseCommit, err := e.resolveBaseCommit(ctx, destinationDir, plan.Workflow.Worktree.Base)
	if err != nil {
		return err
	}
	state.worktreeBaseCommit = baseCommit

	wt, err := provider.Create(ctx, coreports.CreateWorktreeRequest{
		WorkflowName: plan.Workflow.Name,
		BaseCommit:   baseCommit,
		WorkingDir:   destinationDir,
		CleanPolicy:  coreports.WorktreeCleanRequire,
	})
	if err != nil {
		return err
	}
	state.worktree = wt
	state.worktreePath = wt.Path
	state.baseWorkingDir = wt.Path

	artifact := map[string]any{
		"enabled":      true,
		"provider":     agentProviderName,
		"git_provider": providerName,
		"name":         wt.Name,
		"path":         wt.Path,
		"base_commit":  baseCommit,
		"destination":  destinationDir,
	}
	data, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal worktree artifact: %w", err)
	}
	maskedData := []byte(state.masker.MaskString(string(data)))
	art := corerun.Artifact{
		ID:           "worktree/status.json",
		Name:         "status.json",
		RelativePath: "worktree/status.json",
		MediaType:    "application/json",
		Kind:         corerun.ArtifactKindCustom,
	}
	if err := e.svc.Runs.SaveArtifact(ctx, state.runID, art, maskedData); err != nil {
		return fmt.Errorf("failed to save worktree status artifact: %w", err)
	}
	state.recordArtifact(1)
	_ = e.emitState(ctx, state, corerun.Event{Type: "artifact.created", Data: map[string]any{"id": art.ID, "name": art.Name, "kind": art.Kind, "size_bytes": art.SizeBytes}})

	eventData := map[string]any{
		"enabled":      true,
		"provider":     agentProviderName,
		"git_provider": providerName,
		"name":         wt.Name,
		"path":         wt.Path,
		"base_commit":  baseCommit,
		"destination":  destinationDir,
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "worktree.created", Data: eventData})
	return nil
}

func (e *Executor) resolveBaseCommit(ctx context.Context, workingDir string, base string) (string, error) {
	if base != "current" {
		return base, nil
	}
	res, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{
		Command:    "git rev-parse HEAD",
		WorkingDir: workingDir,
	})
	if err != nil || res.ExitCode != 0 {
		return "", fmt.Errorf("unable to resolve current HEAD: %w", err)
	}
	return strings.TrimSpace(res.Stdout), nil
}

func (e *Executor) restoreWorktree(ctx context.Context, state *ExecutionState, checkpoint corerun.Checkpoint) error {
	if checkpoint.Worktree == nil || !checkpoint.Worktree.Enabled {
		return fmt.Errorf("checkpoint for worktree-enabled workflow is missing worktree state")
	}
	wtCheckpoint := checkpoint.Worktree
	if e.svc.Worktrees == nil {
		return fmt.Errorf("worktree enabled but no worktree registry configured")
	}
	providerName := wtCheckpoint.Provider
	if providerName == "" || providerName == "pi" {
		providerName = internalGitWorktreeProvider
	}
	provider, ok := e.svc.Worktrees.Get(providerName)
	if !ok {
		return fmt.Errorf("worktree git provider %q not available", providerName)
	}
	agentProviderName := wtCheckpoint.AgentProvider
	if agentProviderName == "" {
		agentProviderName = checkpoint.Workflow.Worktree.Provider
	}
	if agentProviderName == "" {
		agentProviderName = "codex"
	}
	if wtCheckpoint.Path == "" {
		return fmt.Errorf("checkpoint worktree path is empty")
	}
	info, err := os.Stat(wtCheckpoint.Path)
	if err != nil {
		return fmt.Errorf("checkpoint worktree path %q is not usable: %w", wtCheckpoint.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("checkpoint worktree path %q is not a directory", wtCheckpoint.Path)
	}
	if wtCheckpoint.DestinationWorkingDir == "" {
		return fmt.Errorf("checkpoint worktree destination is empty")
	}
	currentHead := e.currentGitHead(ctx, wtCheckpoint.DestinationWorkingDir)
	if currentHead == "" {
		return fmt.Errorf("unable to resolve destination HEAD for %q", wtCheckpoint.DestinationWorkingDir)
	}
	if currentHead != wtCheckpoint.BaseCommit {
		_ = e.emitState(ctx, state, corerun.Event{
			Type: "worktree.resume_drift_detected",
			Data: map[string]any{
				"base_commit":      wtCheckpoint.BaseCommit,
				"destination_head": currentHead,
				"destination":      wtCheckpoint.DestinationWorkingDir,
			},
		})
	}

	wt := coreports.Worktree{
		ID:           wtCheckpoint.ID,
		Name:         wtCheckpoint.Name,
		Path:         wtCheckpoint.Path,
		Branch:       wtCheckpoint.Branch,
		BaseCommit:   wtCheckpoint.BaseCommit,
		WorkflowName: wtCheckpoint.WorkflowName,
	}
	if wt.WorkflowName == "" {
		wt.WorkflowName = checkpoint.Workflow.Name
	}
	if wt.BaseCommit == "" {
		wt.BaseCommit = wtCheckpoint.BaseCommit
	}
	if _, err := provider.Status(ctx, wt); err != nil {
		return fmt.Errorf("worktree status failed during resume: %w", err)
	}

	state.worktreeEnabled = true
	state.worktreeProvider = providerName
	state.worktreeAgentProvider = agentProviderName
	state.worktree = wt
	state.worktreePath = wt.Path
	state.worktreeBaseCommit = wtCheckpoint.BaseCommit
	state.destinationWorkingDir = wtCheckpoint.DestinationWorkingDir
	state.baseWorkingDir = wt.Path
	return nil
}
