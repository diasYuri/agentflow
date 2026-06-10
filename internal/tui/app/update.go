package app

import (
	tea "github.com/charmbracelet/bubbletea"
)

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.handleWindowSizeMsg(msg)
	case DaemonStatusMsg:
		return m.handleDaemonStatusMsg(msg)
	case RunsListMsg:
		return m.handleRunsListMsg(msg)
	case RunDetailMsg:
		return m.handleRunDetailMsg(msg)
	case RunLogsMsg:
		return m.handleRunLogsMsg(msg)
	case RunEventsMsg:
		return m.handleRunEventsMsg(msg)
	case RunArtifactsMsg:
		return m.handleRunArtifactsMsg(msg)
	case ArtifactMsg:
		return m.handleArtifactMsg(msg)
	case RunNodesMsg:
		return m.handleRunNodesMsg(msg)
	case RunPlanMsg:
		return m.handleRunPlanMsg(msg)
	case ControlMsg:
		return m.handleControlMsg(msg)
	case WorkflowsListMsg:
		return m.handleWorkflowsListMsg(msg)
	case WorkflowValidateMsg:
		return m.handleWorkflowValidateMsg(msg)
	case WorkflowGraphMsg:
		return m.handleWorkflowGraphMsg(msg)
	case WorkflowDryRunMsg:
		return m.handleWorkflowDryRunMsg(msg)
	case tickMsg:
		return m.handleTick(msg)
	case tea.KeyMsg:
		if handled, cmd := m.handleKeyMsg(msg); handled {
			return m, cmd
		}
	case tea.MouseMsg:
		if handled, cmd := m.handleMouseMsg(msg); handled {
			return m, cmd
		}
	}

	// Pass unhandled messages to the current view so local widgets can react.
	m.currentView().Update(msg)
	return m, nil
}
