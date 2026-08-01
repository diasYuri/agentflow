package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/bootstrap"
	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (m *Manager) ApproveWorkflow(runID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunWaitingApproval {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only wait_approval runs can be approved", runID, current.Status)
	}
	if current.Request == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request; cannot approve", runID)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	var checkpoint corerun.Checkpoint
	if err := readJSONFile(checkpointPath, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	if checkpoint.Approval == nil || checkpoint.Approval.NodeID == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q checkpoint is missing approval state", runID)
	}
	approval := *checkpoint.Approval
	if checkpoint.Nodes == nil {
		checkpoint.Nodes = map[string]corerun.NodeResult{}
	}
	if _, exists := checkpoint.Nodes[approval.NodeID]; !exists {
		checkpoint.Nodes[approval.NodeID] = corerun.NodeResult{
			RunID:    runID,
			NodeID:   approval.NodeID,
			Status:   corerun.NodeSuccess,
			Output:   map[string]any{"decision": "approved", "message": approval.Message},
			Stdout:   "",
			Stderr:   "",
			Duration: 0,
			Attempts: 1,
		}
	}
	checkpoint.Status = corerun.RunRunning
	checkpoint.Approval = nil
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	m.mu.Lock()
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

func (m *Manager) RejectWorkflow(runID, reason string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunWaitingApproval {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only wait_approval runs can be rejected", runID, current.Status)
	}
	if reason == "" {
		if current.ApprovalMessage != "" {
			reason = "approval rejected: " + current.ApprovalMessage
		} else {
			reason = "approval rejected"
		}
	}
	if m.executions != nil {
		if err := m.executions.Fail(context.Background(), coreworkspaceContext(current), workflowExecutionID(current), reason); err != nil && !errors.Is(err, coreexecution.ErrNotFound) {
			return WorkflowRun{}, err
		}
	}
	m.mark(runID, func(run *WorkflowRun) {
		run.Status = corerun.RunFailed
		run.FinishedAt = time.Now()
		run.Error = reason
		run.TerminalError = reason
		run.FailureReason = reason
	})
	if current.RunDir != "" {
		updateSummaryFile(filepath.Join(current.RunDir, "summary.json"), corerun.RunFailed, time.Now())
	}
	m.clearCheckpointForRun(runID)
	run, _ := m.WorkflowStatus(runID)
	return run, nil
}

// RetryNode marks a node for retry and resumes the run from the checkpoint.
// The run must be paused or failed. The node result is cleared so the runtime re-executes it.
func (m *Manager) RetryNode(runID, nodeID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if current.Status != corerun.RunPaused && current.Status != corerun.RunFailed {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only paused or failed runs can retry a node", runID, current.Status)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	var checkpoint corerun.Checkpoint
	if err := readJSONFile(checkpointPath, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	delete(checkpoint.Nodes, nodeID)
	checkpoint.RetryNodeID = nodeID
	checkpoint.Status = corerun.RunRunning
	checkpoint.Reason = ""
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	return m.startResumedService(runID, current.Request)
}

// RerunPartial restarts a terminal run from a specific node, clearing results from that node onward.
func (m *Manager) RerunPartial(runID, fromNodeID string) (WorkflowRun, error) {
	m.mu.Lock()
	record, ok := m.records[runID]
	m.mu.Unlock()
	if !ok {
		return WorkflowRun{}, os.ErrNotExist
	}
	current := record.run
	if !isTerminalRunStatus(current.Status) {
		return WorkflowRun{}, fmt.Errorf("workflow run %q is %s; only terminal runs can be partially rerun", runID, current.Status)
	}
	if current.RunDir == "" {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no run directory", runID)
	}
	checkpointPath := filepath.Join(current.RunDir, "checkpoint.json")
	var checkpoint corerun.Checkpoint
	if err := readJSONFile(checkpointPath, &checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	// Clear results for the target node and all subsequent nodes.
	planPath := filepath.Join(current.RunDir, "plan.json")
	var plan struct {
		Order []string `json:"order"`
	}
	if err := readJSONFile(planPath, &plan); err != nil {
		return WorkflowRun{}, err
	}
	found := false
	for i, id := range plan.Order {
		if id == fromNodeID {
			checkpoint.Cursor = i
			found = true
		}
		if found {
			delete(checkpoint.Nodes, id)
		}
	}
	if !found {
		return WorkflowRun{}, fmt.Errorf("node %q not found in plan", fromNodeID)
	}
	checkpoint.Status = corerun.RunRunning
	checkpoint.Reason = ""
	checkpoint.UpdatedAt = time.Now()
	if err := writeJSONFile(checkpointPath, checkpoint); err != nil {
		return WorkflowRun{}, err
	}
	// Reset summary so the run appears active again.
	if current.RunDir != "" {
		var summary corerun.Summary
		if err := readJSONFile(filepath.Join(current.RunDir, "summary.json"), &summary); err == nil {
			summary.Status = corerun.RunRunning
			summary.FinishedAt = time.Time{}
			_ = writeJSONFile(filepath.Join(current.RunDir, "summary.json"), summary)
		}
	}
	return m.startResumedService(runID, current.Request)
}

// startResumedService creates a new service for a resumed/retry/rerun run.
func (m *Manager) startResumedService(runID string, req *RunWorkflowRequest) (WorkflowRun, error) {
	if req == nil {
		return WorkflowRun{}, fmt.Errorf("workflow run %q has no persisted request", runID)
	}
	runRoot := firstNonEmpty(req.RunRoot, req.OutputDir, m.cfg.RunRoot)
	uc, err := bootstrap.NewRunWorkflowUseCase(bootstrap.RuntimeOptions{
		CodexPath:        firstNonEmpty(req.CodexPath, m.cfg.CodexPath, os.Getenv("AGENTFLOW_CODEX_PATH")),
		ClaudePath:       firstNonEmpty(req.ClaudePath, m.cfg.ClaudePath, os.Getenv("AGENTFLOW_CLAUDE_PATH")),
		PiPath:           firstNonEmpty(req.PiPath, m.cfg.PiPath, os.Getenv("AGENTFLOW_PI_PATH")),
		FakeProviderPath: firstNonEmpty(req.FakeProviderPath, m.cfg.FakeProviderPath, os.Getenv("AGENTFLOW_FAKE_PROVIDER_PATH")),
		LogFormat:        req.LogFormat,
		EventsJSONL:      req.EventsJSONL,
		RunRoot:          runRoot,
		Workflows:        m.workflowRepo,
	})
	if err != nil {
		return WorkflowRun{}, err
	}
	uc.Knowledge = m.knowledge
	providers := m.providersUsedByWorkflow(context.Background(), req.WorkflowRef)
	unhealthy := m.unhealthyProviders(providers)
	if !req.AllowUnhealthyProvider && len(unhealthy) > 0 {
		m.mu.Lock()
		record, ok := m.records[runID]
		if !ok {
			m.mu.Unlock()
			return WorkflowRun{}, os.ErrNotExist
		}
		record.run.Status = corerun.RunPaused
		record.run.PausedAt = time.Now()
		record.run.PauseReason = string(corerun.PauseReasonUnhealthyProvider)
		record.run.Error = "provider_unhealthy: circuit open for " + strings.Join(unhealthy, ",")
		record.run.TerminalError = record.run.Error
		record.run.FailureReason = record.run.Error
		record.run.ResumeQueued = false
		updated := record.run
		m.persistLocked(updated)
		m.mu.Unlock()
		return updated, nil
	}
	service := NewWorkflowRunService(m, uc, *req, runID, true)
	m.mu.Lock()
	record, ok := m.records[runID]
	if !ok {
		m.mu.Unlock()
		return WorkflowRun{}, os.ErrNotExist
	}
	if binding, err := m.startWorkflowExecutionAttempt(&record.run); err != nil {
		if errors.Is(err, coreexecution.ErrCapacityExhausted) {
			queueRunForResume(&record.run)
			updated := record.run
			m.enqueueLocked(runID)
			m.persistLocked(updated)
			m.mu.Unlock()
			m.promoteQueue()
			return updated, nil
		}
		m.mu.Unlock()
		return WorkflowRun{}, err
	} else if binding != nil {
		service.BindExecution(binding)
	}
	record.service = service
	record.run.Status = corerun.RunRunning
	record.run.ResumeQueued = false
	record.run.ResumeCount++
	record.run.PausedAt = time.Time{}
	record.run.PauseReason = ""
	record.run.ApprovalAt = time.Time{}
	record.run.ApprovalNodeID = ""
	record.run.ApprovalMessage = ""
	record.run.Error = ""
	record.run.TerminalError = ""
	record.run.FailureReason = ""
	record.run.FinishedAt = time.Time{}
	updated := record.run
	m.runningCount++
	m.persistLocked(updated)
	m.mu.Unlock()
	m.runSupervisor.Add(service)
	return updated, nil
}

func queueRunForResume(run *WorkflowRun) {
	run.Status = corerun.RunQueued
	run.ResumeQueued = true
	run.QueuedAt = time.Now()
	run.PausedAt = time.Time{}
	run.PauseReason = ""
	run.ApprovalAt = time.Time{}
	run.ApprovalNodeID = ""
	run.ApprovalMessage = ""
	run.Error = ""
	run.TerminalError = ""
	run.FailureReason = ""
	run.FinishedAt = time.Time{}
}
