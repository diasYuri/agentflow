package app

import (
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) handleKeyMsg(msg tea.KeyMsg) (bool, tea.Cmd) {
	if key.Matches(msg, m.keys.Quit) {
		return true, tea.Quit
	}
	if key.Matches(msg, m.keys.Help) {
		m.showHelp = !m.showHelp
		return true, nil
	}
	if key.Matches(msg, m.keys.NextRoute) {
		idx := RouteIndex(m.route)
		return true, m.setRoute(RouteFromIndex(idx + 1))
	}
	if key.Matches(msg, m.keys.PrevRoute) {
		idx := RouteIndex(m.route)
		return true, m.setRoute(RouteFromIndex(idx - 1))
	}

	if m.route == RouteDashboard {
		if msg.String() == "enter" {
			if run, ok := m.dashboard.SelectedRun(); ok {
				return true, m.switchToRun(run.ID)
			}
		}
	}

	if m.route == RouteRuns {
		if handled, cmd := m.handleRunsRouteKeyMsg(msg); handled {
			return true, cmd
		}
	}

	if m.route == RouteArtifacts {
		if handled, cmd := m.handleArtifactsRouteKeyMsg(msg); handled {
			return true, cmd
		}
	}

	if m.route == RouteSettings {
		if handled, cmd := m.handleSettingsRouteKeyMsg(msg); handled {
			return true, cmd
		}
	}

	if m.route == RouteWorkflows {
		if handled, cmd := m.handleWorkflowsRouteKeyMsg(msg); handled {
			return true, cmd
		}
	}

	if cmd := m.handleRouteShortcutKey(msg); cmd != nil {
		return true, cmd
	}

	return false, nil
}

func (m *Model) handleRunsRouteKeyMsg(msg tea.KeyMsg) (bool, tea.Cmd) {
	m.runs.Update(msg)
	if confirming := m.runs.Confirming(); confirming != "" {
		switch msg.String() {
		case "y":
			m.runs.SetConfirming("")
			return true, m.controlRunCommand(confirming)
		case "n", "esc":
			m.runs.SetConfirming("")
			return true, nil
		}
		return false, nil
	}

	switch msg.String() {
	case "c":
		if canControlStatus(m.runDetail.Status, "cancel") {
			m.runs.SetConfirming("cancel")
		}
	case "p":
		if canControlStatus(m.runDetail.Status, "pause") {
			m.runs.SetConfirming("pause")
		}
	case "r":
		if canControlStatus(m.runDetail.Status, "resume") {
			m.runs.SetConfirming("resume")
		}
	}
	return false, nil
}

func (m *Model) controlRunCommand(action string) tea.Cmd {
	switch action {
	case "cancel":
		return cancelRunCmd(m.client, m.selectedRunID)
	case "pause":
		return pauseRunCmd(m.client, m.selectedRunID)
	case "resume":
		return resumeRunCmd(m.client, m.selectedRunID)
	default:
		return nil
	}
}

func (m *Model) handleArtifactsRouteKeyMsg(msg tea.KeyMsg) (bool, tea.Cmd) {
	m.artifacts.Update(msg)
	if msg.String() == "enter" {
		if art, ok := m.artifacts.SelectedArtifact(); ok && m.selectedRunID != "" {
			return true, fetchArtifactCmd(m.client, m.selectedRunID, art.ID)
		}
	}
	return false, nil
}

func (m *Model) handleSettingsRouteKeyMsg(msg tea.KeyMsg) (bool, tea.Cmd) {
	m.settings.Update(msg)
	if msg.String() == "s" {
		return true, m.saveSettings()
	}
	return false, nil
}

func (m *Model) handleWorkflowsRouteKeyMsg(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "v":
		if wf, ok := m.workflows.SelectedWorkflow(); ok {
			return true, validateWorkflowCmd(m.client, wf.Path)
		}
	case "g":
		if wf, ok := m.workflows.SelectedWorkflow(); ok {
			return true, graphWorkflowCmd(m.client, wf.Path)
		}
	case "d":
		if wf, ok := m.workflows.SelectedWorkflow(); ok {
			return true, dryRunWorkflowCmd(m.client, wf.Path, nil, nil)
		}
	}
	return false, nil
}

func (m *Model) handleRouteShortcutKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "1":
		return m.setRoute(RouteDashboard)
	case "2":
		return m.setRoute(RouteWorkflows)
	case "3":
		return m.setRoute(RouteRuns)
	case "4":
		return m.setRoute(RouteLogs)
	case "5":
		return m.setRoute(RouteArtifacts)
	case "6":
		return m.setRoute(RouteSettings)
	default:
		return nil
	}
}

func (m *Model) handleMouseMsg(msg tea.MouseMsg) (bool, tea.Cmd) {
	if !m.opts.Mouse {
		return true, nil
	}
	if m.zoneManager == nil {
		return false, nil
	}
	if msg.Action != tea.MouseActionRelease || msg.Button != tea.MouseButtonLeft {
		return false, nil
	}
	for _, routeName := range []string{"dashboard", "workflows", "runs", "logs", "artifacts", "settings"} {
		zoneInfo := m.zoneManager.Get("sidebar_" + routeName)
		if zoneInfo != nil && zoneInfo.InBounds(msg) {
			return true, m.setRoute(Route(routeName))
		}
	}
	return false, nil
}

func (m *Model) handleTick(msg tickMsg) (tea.Model, tea.Cmd) {
	if !m.polling[msg.kind] {
		return m, nil
	}
	switch msg.kind {
	case tickDaemon:
		return m, tea.Batch(
			refreshDaemonStatusCmd(m.client),
			tickCmd(tickDaemon, "", daemonTickInterval),
		)
	case tickRuns:
		return m, tea.Batch(
			fetchRunsCmd(m.client),
			tickCmd(tickRuns, "", runsTickInterval),
		)
	case tickRunDetail:
		if m.selectedRunID == "" {
			m.polling[tickRunDetail] = false
			return m, nil
		}
		if m.runDetail.Status != "" && isTerminalStatus(m.runDetail.Status) {
			m.polling[tickRunDetail] = false
			return m, nil
		}
		cmds := []tea.Cmd{
			fetchRunDetailCmd(m.client, m.selectedRunID),
			tickCmd(tickRunDetail, m.selectedRunID, runDetailInterval),
		}
		return m, tea.Batch(cmds...)
	case tickRunEvents:
		if m.selectedRunID == "" {
			m.polling[tickRunEvents] = false
			return m, nil
		}
		cursor := m.runEventCursors[m.selectedRunID]
		cmds := []tea.Cmd{
			fetchRunEventsCmd(m.client, m.selectedRunID, cursor),
			tickCmd(tickRunEvents, m.selectedRunID, runEventsInterval),
		}
		if m.runDetail.Status != "" && isTerminalStatus(m.runDetail.Status) {
			m.polling[tickRunEvents] = false
		}
		return m, tea.Batch(cmds...)
	case tickRunLogs:
		if m.selectedRunID == "" {
			m.polling[tickRunLogs] = false
			return m, nil
		}
		if m.runDetail.Status != "" && isTerminalStatus(m.runDetail.Status) {
			m.polling[tickRunLogs] = false
			return m, nil
		}
		return m, tea.Batch(
			fetchRunLogsCmd(m.client, m.selectedRunID),
			tickCmd(tickRunLogs, m.selectedRunID, runLogsInterval),
		)
	}
	return m, nil
}
