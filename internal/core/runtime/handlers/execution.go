package handlers

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sync/semaphore"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type Executor struct {
	svc Services
}

const internalGitWorktreeProvider = "git"

var errRunPaused = errors.New("run paused")
var errRunWaitingApproval = errors.New("run waiting approval")

func Execute(ctx context.Context, svc Services, req ExecutionRequest) (Result, error) {
	return (&Executor{svc: svc}).execute(ctx, req)
}

func (e *Executor) execute(ctx context.Context, req ExecutionRequest) (Result, error) {
	if req.ResumeRunID != "" {
		return e.resume(ctx, req)
	}
	now := e.now()
	runID := req.RunID
	if runID == "" {
		runID = NewRunID(req.Plan.Workflow.Name, now)
	}
	secrets, err := loadSecrets(req.Plan.Workflow)
	if err != nil {
		return Result{}, err
	}
	handle, err := e.svc.Runs.CreateRun(ctx, corerun.RunMetadata{
		RunID:                 runID,
		Workflow:              req.Plan.Workflow.Name,
		WorkflowPath:          req.WorkflowSourcePath,
		StartedAt:             now,
		Tag:                   req.Tag,
		Source:                req.Source,
		GoalText:              req.GoalText,
		RefinedGoal:           req.RefinedGoal,
		GeneratedWorkflowPath: req.GeneratedWorkflowPath,
		Workspace:             req.Workspace.Normalize(),
	})
	if err != nil {
		return Result{}, err
	}
	if err := e.svc.Runs.SaveWorkflow(ctx, runID, req.WorkflowSourcePath, req.Plan.Workflow, req.Plan); err != nil {
		return Result{}, err
	}
	if opener, ok := e.svc.Events.(interface{ Open(string) error }); ok {
		if err := opener.Open(filepath.Join(handle.Dir, "events.jsonl")); err != nil {
			return Result{}, err
		}
	}
	state := newExecutionState(runID, req.Plan, req.Inputs, secrets, corerun.NewSecretMasker(secrets), now)
	state.workspace = req.Workspace.Normalize()
	state.actor = req.Actor
	state.workflowPath = req.WorkflowSourcePath
	state.pause = req.Pause
	state.tag = req.Tag
	state.onProviderDeath = e.svc.OnProviderDeath
	state.onProviderSuccess = e.svc.OnProviderSuccess

	destinationDir := req.WorkingDir
	if destinationDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return Result{}, fmt.Errorf("unable to determine working directory: %w", err)
		}
		destinationDir = wd
	}
	destinationDir = filepath.Clean(destinationDir)
	state.destinationWorkingDir = destinationDir
	state.baseWorkingDir = destinationDir

	if err := e.emitState(ctx, state, corerun.Event{Type: "run.created", Data: map[string]any{"dir": handle.Dir}}); err != nil {
		return Result{}, err
	}
	_ = e.emitState(ctx, state, corerun.Event{Type: "run.started"})
	state.addTimeline(corerun.TimelineEntry{Timestamp: e.now(), Type: "run.started"})

	globalLimit := req.Plan.Workflow.Execution.MaxConcurrency
	if globalLimit <= 0 {
		globalLimit = 1
	}
	state.global = semaphore.NewWeighted(int64(globalLimit))
	if err := e.saveCheckpoint(ctx, state, true, 0, "", ""); err != nil {
		return Result{}, err
	}
	if err := e.runHooks(ctx, state, coreworkflow.HookPhaseBeforeRun); err != nil {
		return e.finish(ctx, req.Plan, state, corerun.RunFailed, err)
	}
	if err := e.setupWorktree(ctx, state, req.Plan, destinationDir); err != nil {
		return e.finish(ctx, req.Plan, state, corerun.RunFailed, err)
	}
	if err := e.saveCheckpoint(ctx, state, true, 0, "", ""); err != nil {
		return Result{}, err
	}
	if err := e.executeNodes(ctx, state, req.Plan, 0); err != nil {
		if errors.Is(err, context.Canceled) {
			return e.finish(ctx, req.Plan, state, corerun.RunCancelled, err)
		}
		if errors.Is(err, errRunPaused) {
			return e.finish(ctx, req.Plan, state, corerun.RunPaused, nil)
		}
		if errors.Is(err, errRunWaitingApproval) {
			return e.finish(ctx, req.Plan, state, corerun.RunWaitingApproval, nil)
		}
		return e.finish(ctx, req.Plan, state, corerun.RunFailed, err)
	}
	return e.finish(ctx, req.Plan, state, corerun.RunSuccess, nil)
}

func NewRunID(workflowName string, now time.Time) string {
	_ = workflowName
	bucket := now.UTC().Unix() / 600
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	encoded := make([]byte, 5)
	for i := len(encoded) - 1; i >= 0; i-- {
		encoded[i] = alphabet[bucket%36]
		bucket /= 36
	}
	salt := alphabet[rand.New(rand.NewSource(now.UnixNano())).Intn(36)]
	return fmt.Sprintf("%s%c", string(encoded), salt)
}
