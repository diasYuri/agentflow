package daemon

import (
	"sort"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (m *Manager) ListWorkflows() []WorkflowRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	runs := make([]WorkflowRun, 0, len(m.records))
	for _, record := range m.records {
		record.run = m.refreshRun(record.run, record.service != nil)
		runs = append(runs, record.run)
	}
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].StartedAt.After(runs[j].StartedAt)
	})
	return runs
}

func (m *Manager) WorkflowStatus(runID string) (WorkflowRun, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.records[runID]
	if !ok {
		return WorkflowRun{}, false
	}
	record.run = m.refreshRun(record.run, record.service != nil)
	return record.run, true
}

func (m *Manager) workflowRunSnapshot(runID string) (WorkflowRun, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.records[runID]
	if !ok {
		return WorkflowRun{}, false
	}
	return record.run, true
}

func isTerminalRunStatus(status corerun.RunStatus) bool {
	return status == corerun.RunSuccess || status == corerun.RunFailed || status == corerun.RunCancelled
}
