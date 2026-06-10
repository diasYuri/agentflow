package app

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/client"
)

func (m *Model) handleWindowSizeMsg(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	m.layout()
	return m, nil
}

func (m *Model) handleDaemonStatusMsg(msg DaemonStatusMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		if quit, ok := m.handleDaemonStatusError(msg.Err); ok {
			return m, quit
		}
	} else {
		m.daemonState = msg.State
	}
	m.updateDaemonPresentation()
	return m, nil
}

func (m *Model) handleDaemonStatusError(err error) (tea.Cmd, bool) {
	if client.IsDaemonUnavailable(err) {
		if m.opts.Daemon {
			m.daemonState = client.DaemonState{Status: client.DaemonRequiredMissing}
			return tea.Quit, true
		}
		m.daemonState = client.DaemonState{Status: client.DaemonUnavailable}
		return nil, false
	}
	m.daemonState = client.DaemonState{Status: client.DaemonUnknown}
	return nil, false
}

func (m *Model) handleRunsListMsg(msg RunsListMsg) (tea.Model, tea.Cmd) {
	if msg.Err == nil {
		m.runsList = msg.Runs
	}
	m.dashboard.SetRuns(m.runsList)
	return m, nil
}

func (m *Model) handleRunDetailMsg(msg RunDetailMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runDetail = msg.Run
	m.runs.SetRun(m.runDetail)
	return m, nil
}

func (m *Model) handleRunLogsMsg(msg RunLogsMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runLogs = msg.Lines
	if len(m.runLogs) > maxCachedLogLines {
		m.runLogs = m.runLogs[len(m.runLogs)-maxCachedLogLines:]
	}
	m.logs.SetLines(m.runLogs)
	return m, nil
}

func (m *Model) handleRunEventsMsg(msg RunEventsMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runEvents = append(m.runEvents, msg.Batch.Events...)
	if len(m.runEvents) > maxCachedEvents {
		m.runEvents = m.runEvents[len(m.runEvents)-maxCachedEvents:]
	}
	m.runEventCursors[msg.RunID] = msg.Batch.NextCursor
	if !msg.Batch.HasMore {
		m.polling[tickRunEvents] = false
	}
	m.runs.SetEvents(m.runEvents)
	m.logs.SetEvents(m.runEvents)
	return m, nil
}

func (m *Model) handleRunArtifactsMsg(msg RunArtifactsMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runArtifacts = msg.Artifacts
	m.artifacts.SetArtifacts(m.runArtifacts)
	return m, nil
}

func (m *Model) handleArtifactMsg(msg ArtifactMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.artifacts.SetPreview(client.ArtifactSummary{}, msg.Err)
		return m, nil
	}
	m.artifacts.SetPreview(msg.Artifact, nil)
	return m, nil
}

func (m *Model) handleRunNodesMsg(msg RunNodesMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runNodes = msg.Nodes
	m.runs.SetNodes(m.runNodes)
	return m, nil
}

func (m *Model) handleRunPlanMsg(msg RunPlanMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || msg.RunID != m.selectedRunID {
		return m, nil
	}
	m.runPlan = msg.Plan
	return m, nil
}

func (m *Model) handleControlMsg(msg ControlMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || m.selectedRunID == "" {
		return m, nil
	}
	m.polling[tickRunEvents] = true
	m.polling[tickRunDetail] = true
	m.polling[tickRunLogs] = true
	return m, tea.Batch(
		fetchRunDetailCmd(m.client, m.selectedRunID),
		fetchRunLogsCmd(m.client, m.selectedRunID),
		fetchRunNodesCmd(m.client, m.selectedRunID),
		fetchRunEventsCmd(m.client, m.selectedRunID, m.runEventCursors[m.selectedRunID]),
		tickCmd(tickRunEvents, m.selectedRunID, runEventsInterval),
		tickCmd(tickRunDetail, m.selectedRunID, runDetailInterval),
		tickCmd(tickRunLogs, m.selectedRunID, runLogsInterval),
	)
}

func (m *Model) handleWorkflowsListMsg(msg WorkflowsListMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.workflows.SetListError(msg.Err)
		return m, nil
	}
	m.workflowsList = msg.Workflows
	m.workflows.SetWorkflows(m.workflowsList)
	if m.selectedWorkflowRef != "" {
		for i, wf := range m.workflowsList {
			if workflowMatchesRef(wf, m.selectedWorkflowRef) {
				m.workflows.SelectByIndex(i)
				break
			}
		}
	}
	return m, nil
}

func (m *Model) handleWorkflowValidateMsg(msg WorkflowValidateMsg) (tea.Model, tea.Cmd) {
	m.workflows.SetValidationResult(msg.Ref, msg.Err)
	return m, nil
}

func (m *Model) handleWorkflowGraphMsg(msg WorkflowGraphMsg) (tea.Model, tea.Cmd) {
	m.workflows.SetGraphResult(msg.Ref, msg.Output)
	return m, nil
}

func (m *Model) handleWorkflowDryRunMsg(msg WorkflowDryRunMsg) (tea.Model, tea.Cmd) {
	m.workflows.SetDryRunResult(msg.Ref, msg.Output)
	return m, nil
}
