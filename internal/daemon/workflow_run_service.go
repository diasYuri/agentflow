package daemon

import (
	"context"
	"sync"

	"github.com/thejerf/suture/v4"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

type WorkflowRunService struct {
	manager *Manager
	uc      *runworkflow.RunWorkflowUseCase
	req     RunWorkflowRequest
	runID   string
	resume  bool
	pause   *runworkflow.PauseController

	mu              sync.Mutex
	cancel          context.CancelFunc
	cancelRequested bool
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
	s.mu.Lock()
	s.cancel = cancel
	if s.cancelRequested {
		cancel()
	}
	s.mu.Unlock()
	defer func() {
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
	result, err := s.uc.Run(runCtx, opts)
	s.manager.finish(s.runID, result, err)
	return suture.ErrDoNotRestart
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
