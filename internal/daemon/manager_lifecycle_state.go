package daemon

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

func (m *Manager) refreshRun(run WorkflowRun, active bool) WorkflowRun {
	logMemStats(m.logger, "refreshRun start", slog.String("run_id", run.ID))
	progress, err := loadProgress(run.RunDir)
	logMemStats(m.logger, "refreshRun end", slog.String("run_id", run.ID), slog.Int("total_steps", progress.TotalSteps), slog.Int("completed_steps", len(progress.CompletedSteps)), slog.Int("pending_steps", len(progress.PendingSteps)), slog.Int("recent_events", len(progress.RecentEvents)))
	if err != nil {
		return run
	}
	run.CurrentStep = progress.CurrentStep
	run.CompletedSteps = progress.CompletedSteps
	run.PendingSteps = progress.PendingSteps
	run.TotalSteps = progress.TotalSteps
	if run.TerminalError == "" {
		run.TerminalError = progress.TerminalError
	}
	if run.Error == "" {
		run.Error = progress.TerminalError
	}
	if len(progress.RecentEvents) > 0 {
		run.RecentEvents = progress.RecentEvents
	}
	if progress.Paused && !active && run.Status != corerun.RunQueued && run.Status != corerun.RunCancelled && run.Status != corerun.RunSuccess && run.Status != corerun.RunFailed {
		run.Status = corerun.RunPaused
		if run.PauseReason == "" && progress.PauseReason != "" {
			run.PauseReason = progress.PauseReason
		}
	}
	if run.Status == corerun.RunPaused && run.PauseReason == "" && progress.PauseReason != "" {
		run.PauseReason = progress.PauseReason
	}
	if progress.ApprovalPending && run.Status != corerun.RunQueued && run.Status != corerun.RunCancelled && run.Status != corerun.RunSuccess && run.Status != corerun.RunFailed {
		run.Status = corerun.RunWaitingApproval
	}
	if run.ApprovalNodeID == "" && progress.ApprovalNodeID != "" {
		run.ApprovalNodeID = progress.ApprovalNodeID
	}
	if run.ApprovalMessage == "" && progress.ApprovalMessage != "" {
		run.ApprovalMessage = progress.ApprovalMessage
	}
	if run.FailureReason == "" && (run.Status == corerun.RunFailed || run.Status == corerun.RunPaused) {
		if run.Error != "" {
			run.FailureReason = run.Error
		} else if run.TerminalError != "" {
			run.FailureReason = run.TerminalError
		}
	}
	return run
}

func (m *Manager) markRunning(runID string) {
	m.mark(runID, func(run *WorkflowRun) {
		if isTerminalRunStatus(run.Status) {
			return
		}
		run.Status = corerun.RunRunning
		run.CurrentStep = ""
		run.TerminalError = ""
	})
}

func (m *Manager) finish(runID string, result runworkflow.RunResult, err error) {
	m.mark(runID, func(run *WorkflowRun) {
		wasCancelled := run.Status == corerun.RunCancelled
		if result.RunDir != "" {
			run.RunDir = result.RunDir
		}
		if wasCancelled {
			applyProgress(run, result.Summary)
			run.Status = corerun.RunCancelled
			if run.FinishedAt.IsZero() {
				run.FinishedAt = time.Now()
			}
			run.ResumeQueued = false
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FailureReason = ""
			if err != nil && run.Error == "" {
				run.Error = err.Error()
				run.TerminalError = err.Error()
			}
			return
		}
		if result.Status != "" {
			run.Status = result.Status
		}
		applyProgress(run, result.Summary)
		if result.Status == corerun.RunPaused {
			run.ResumeQueued = false
			run.PausedAt = time.Now()
			if run.PauseReason == "" {
				if result.PauseReason != "" {
					run.PauseReason = string(result.PauseReason)
				} else {
					run.PauseReason = string(corerun.PauseReasonPauseWhenFail)
				}
			}
			run.FailureReason = result.FailureReason
			run.FinishedAt = time.Time{}
			run.Error = ""
			run.TerminalError = ""
			return
		}
		if result.Status == corerun.RunWaitingApproval {
			run.ResumeQueued = false
			run.ApprovalAt = time.Now()
			run.ApprovalNodeID = result.ApprovalNodeID
			run.ApprovalMessage = result.ApprovalMessage
			run.PausedAt = time.Time{}
			run.PauseReason = ""
			run.FinishedAt = time.Time{}
			run.FailureReason = ""
			run.Error = ""
			run.TerminalError = ""
			return
		}
		run.FinishedAt = time.Now()
		run.ResumeQueued = false
		run.PausedAt = time.Time{}
		run.PauseReason = ""
		run.FailureReason = result.FailureReason
		if err != nil {
			run.Error = err.Error()
			run.TerminalError = err.Error()
			if run.Status == "" || run.Status == corerun.RunRunning {
				run.Status = corerun.RunFailed
			}
		} else {
			run.Error = ""
			run.TerminalError = ""
		}
	})
	m.releaseRunSlot(runID)
	if err != nil {
		if !errors.Is(err, context.Canceled) && result.Status != corerun.RunCancelled {
			m.logger.Error("workflow finished with error", "run_id", runID, "error", err)
			return
		}
		m.logger.Info("workflow cancelled", "run_id", runID, "error", err)
	}
	if result.Status == corerun.RunPaused {
		m.logger.Info("workflow paused", "run_id", runID)
		return
	}
	if result.Status == corerun.RunWaitingApproval {
		m.logger.Info("workflow waiting approval", "run_id", runID)
		return
	}
	m.logger.Info("workflow finished", "run_id", runID, "status", result.Status)

	// Hand the run off to the heal supervisor. The
	// supervisor checks whether the run has a pending
	// `heal.json` marker and, if the run finished in a
	// healable terminal state, runs the heal as a
	// supervised service. Safe to call when no
	// supervisor is configured (the manager is nil in
	// tests).
	if m.healSupervisor != nil {
		m.healSupervisor.enqueueOnFinish(runID, result)
	}
}

func (m *Manager) releaseRunSlot(runID string) {
	m.mu.Lock()
	if record, ok := m.records[runID]; ok {
		record.service = nil
	}
	if m.runningCount > 0 {
		m.runningCount--
	}
	m.mu.Unlock()
	m.promoteQueue()
}

func (m *Manager) mark(runID string, update func(*WorkflowRun)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if record, ok := m.records[runID]; ok {
		update(&record.run)
		m.persistLocked(record.run)
	}
}

func (m *Manager) cancelAll() {
	m.mu.Lock()
	records := make([]*runRecord, 0, len(m.records))
	for _, record := range m.records {
		records = append(records, record)
	}
	m.mu.Unlock()
	for _, record := range records {
		if record.service != nil {
			record.service.Cancel()
		}
	}
}

func (m *Manager) loadPersistedRuns(ctx context.Context) {
	if m.store == nil {
		return
	}
	runs, err := m.store.LoadRuns(ctx)
	if err != nil {
		m.logger.Error("load persisted workflow runs", "error", err)
		return
	}
	for _, run := range runs {
		switch run.Status {
		case corerun.RunRunning:
			if m.executions != nil {
				err := m.executions.Fail(ctx, coreworkspaceContext(run), workflowExecutionID(run), "daemon restarted while workflow was running")
				if err != nil && !errors.Is(err, coreexecution.ErrNotFound) && !errors.Is(err, coreexecution.ErrInvalidTransition) {
					m.logger.Error("finalize recovered workflow execution", "run_id", run.ID, "error", err)
				}
			}
			run.Status = corerun.RunFailed
			run.FinishedAt = time.Now()
			run.Error = "daemon restarted while workflow was running"
			run.TerminalError = run.Error
			run.FailureReason = "daemon_restarted"
			m.persist(run)
			m.records[run.ID] = &runRecord{run: run}
		case corerun.RunQueued:
			// Re-enqueue runs that were waiting when the daemon stopped.
			m.records[run.ID] = &runRecord{run: run}
			m.enqueueLocked(run.ID)
		case corerun.RunPaused, corerun.RunWaitingApproval:
			// Preserve pause/approval state across restarts.
			m.records[run.ID] = &runRecord{run: run}
		default:
			// Terminal states and created are loaded as-is.
			m.records[run.ID] = &runRecord{run: run}
		}
	}
}

func (m *Manager) persist(run WorkflowRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.persistLocked(run)
}

func (m *Manager) persistLocked(run WorkflowRun) {
	if m.store == nil {
		return
	}
	if err := m.store.UpsertRun(context.Background(), run); err != nil {
		m.logger.Error("persist workflow run", "run_id", run.ID, "error", err)
	}
}

func (m *Manager) clearCheckpointForRun(runID string) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return
	}
	if record.run.RunDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(record.run.RunDir, "checkpoint.json"))
}
