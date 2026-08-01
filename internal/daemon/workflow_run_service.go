package daemon

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/thejerf/suture/v4"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

type WorkflowRunService struct {
	manager   *Manager
	uc        *runworkflow.RunWorkflowUseCase
	req       RunWorkflowRequest
	runID     string
	resume    bool
	pause     *runworkflow.PauseController
	execution *workflowExecutionBinding

	mu              sync.Mutex
	cancel          context.CancelFunc
	cancelRequested bool
}

func (s *WorkflowRunService) BindExecution(binding *workflowExecutionBinding) {
	s.execution = binding
}

func NewWorkflowRunService(manager *Manager, uc *runworkflow.RunWorkflowUseCase, req RunWorkflowRequest, runID string, resume bool) *WorkflowRunService {
	return &WorkflowRunService{
		manager: manager,
		uc:      uc,
		req:     req,
		runID:   runID,
		resume:  resume,
		pause:   runworkflow.NewPauseController(),
	}
}

func (s *WorkflowRunService) Serve(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	var stopRenew context.CancelFunc
	if s.execution != nil {
		var renewCtx context.Context
		renewCtx, stopRenew = context.WithCancel(runCtx)
		go s.renewExecutionLease(renewCtx)
	}
	s.mu.Lock()
	s.cancel = cancel
	if s.cancelRequested {
		cancel()
	}
	s.mu.Unlock()
	defer func() {
		if stopRenew != nil {
			stopRenew()
		}
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
		cancel()
	}()

	s.manager.markRunning(s.runID)
	opts := runOptions(s.req, s.runID)
	if s.resume {
		opts = resumeOptions(s.req, s.runID)
	}
	opts.Pause = s.pause
	opts.Actor = s.manager.knowledgeActor
	result, err := s.uc.Run(runCtx, opts)
	s.finishExecution(result, err)
	s.manager.finish(s.runID, result, err)
	return suture.ErrDoNotRestart
}

func (s *WorkflowRunService) finishExecution(result runworkflow.RunResult, runErr error) {
	if s.execution == nil {
		return
	}
	if result.Status == corerun.RunPaused || result.Status == corerun.RunWaitingApproval {
		if result.RunDir != "" {
			_ = s.execution.service.Checkpoint(context.Background(), s.execution.attempt.ExecutionID, coreexecution.CheckpointReference{ID: result.RunDir + "/checkpoint.json", Version: 1}, s.execution.currentLease())
		}
		_ = s.execution.service.Pause(context.Background(), s.execution.scope, s.execution.attempt.ExecutionID)
		return
	}
	status := coreexecution.AttemptSucceeded
	outcome := coreexecution.Outcome{}
	if result.RunDir != "" {
		outcome.ResultRef = result.RunDir
	}
	if result.Status == corerun.RunCancelled || errors.Is(runErr, context.Canceled) {
		status = coreexecution.AttemptCancelled
	} else if runErr != nil || result.Status == corerun.RunFailed {
		status = coreexecution.AttemptFailed
		if runErr != nil {
			outcome.Error = runErr.Error()
		}
	}
	if err := s.execution.service.FinishAttempt(context.Background(), s.execution.attempt, status, outcome, s.execution.currentLease()); err != nil {
		s.manager.logger.Warn("finish execution attempt", "run_id", s.runID, "error", err)
	}
}

func (s *WorkflowRunService) renewExecutionLease(ctx context.Context) {
	ticker := time.NewTicker(workflowExecutionLeaseTTL / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.execution.renew(ctx); err != nil {
				s.manager.logger.Warn("renew execution lease", "run_id", s.runID, "error", err)
				s.RequestPause()
				return
			}
		}
	}
}

func (s *WorkflowRunService) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelRequested = true
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *WorkflowRunService) RequestPause() {
	if s == nil || s.pause == nil {
		return
	}
	s.pause.Request()
}

func applyProgress(run *WorkflowRun, summary corerun.Summary) {
	run.TotalSteps = len(summary.Nodes)
	run.CompletedSteps = run.CompletedSteps[:0]
	run.PendingSteps = run.PendingSteps[:0]
	run.CurrentStep = ""
	for _, id := range sortedNodeIDs(summary.Nodes) {
		node := summary.Nodes[id]
		switch node.Status {
		case corerun.NodeSuccess, corerun.NodeSkipped, corerun.NodeFailed, corerun.NodeCancelled, corerun.NodeTimeout:
			run.CompletedSteps = append(run.CompletedSteps, id)
		default:
			run.PendingSteps = append(run.PendingSteps, id)
			if run.CurrentStep == "" {
				run.CurrentStep = id
			}
		}
	}
	if run.CurrentStep == "" && len(run.PendingSteps) > 0 {
		run.CurrentStep = run.PendingSteps[0]
	}
}
