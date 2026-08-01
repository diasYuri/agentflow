package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (m *Manager) CancelWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	if ok && record.run.Status == corerun.RunQueued {
		if m.executions != nil {
			if err := m.executions.Cancel(context.Background(), coreworkspaceContext(record.run), workflowExecutionID(record.run)); err != nil && !errors.Is(err, coreexecution.ErrInvalidTransition) {
				m.mu.Unlock()
				return WorkflowRun{}, err
			}
		}
		m.removeFromQueueLocked(runID)
		record.run.Status = corerun.RunCancelled
		record.run.FinishedAt = time.Now()
		record.run.ResumeQueued = false
		record.run.FailureReason = ""
		m.persistLocked(record.run)
		m.mu.Unlock()
		return record.run, nil
	}
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	if m.executions != nil {
		if err := m.executions.Cancel(context.Background(), coreworkspaceContext(record.run), workflowExecutionID(record.run)); err != nil && !errors.Is(err, coreexecution.ErrInvalidTransition) {
			return WorkflowRun{}, err
		}
	}
	if record.service != nil {
		record.service.Cancel()
	}
	m.mark(runID, func(run *WorkflowRun) {
		switch run.Status {
		case corerun.RunCreated, corerun.RunRunning:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			if record.service == nil {
				run.Error = "workflow is not active in this daemon process"
			}
			run.FailureReason = ""
		case corerun.RunPaused:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FailureReason = ""
		case corerun.RunWaitingApproval:
			run.Status = corerun.RunCancelled
			run.FinishedAt = time.Now()
			run.ApprovalAt = time.Time{}
			run.ApprovalNodeID = ""
			run.ApprovalMessage = ""
			run.FailureReason = ""
		}
	})
	if run, ok := m.WorkflowStatus(runID); ok && run.RunDir != "" {
		updateSummaryFile(filepath.Join(run.RunDir, "summary.json"), corerun.RunCancelled, time.Now())
	}
	m.clearCheckpointForRun(runID)
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

func (m *Manager) PauseWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	switch current.Status {
	case corerun.RunPaused:
		got, _ := m.WorkflowStatus(runID)
		return got, nil
	case corerun.RunSuccess, corerun.RunFailed, corerun.RunCancelled:
		return WorkflowRun{}, fmt.Errorf("workflow run %q is already %s", runID, current.Status)
	}
	if record.service == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is not active in this daemon process", runID)
	}
	record.service.RequestPause()
	m.mark(runID, func(run *WorkflowRun) {
		if run.PauseReason == "" {
			run.PauseReason = string(corerun.PauseReasonManual)
		}
	})
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

func (m *Manager) ResumeWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	if !ok {
		m.mu.Unlock()
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunPaused {
		m.mu.Unlock()
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only paused runs can be resumed", runID, current.Status)
	}
	if current.Request == nil {
		m.mu.Unlock()
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request; cannot resume", runID)
	}
	queueRunForResume(&record.run)
	updated := record.run
	m.enqueueLocked(runID)
	m.persistLocked(updated)
	m.mu.Unlock()
	m.promoteQueue()
	if current, ok := m.WorkflowStatus(runID); ok {
		return current, nil
	}
	return updated, nil
}
