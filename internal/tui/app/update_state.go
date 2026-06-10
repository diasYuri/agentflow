package app

import (
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/animation"
	"github.com/diasYuri/agentflow/internal/tui/client"
	"github.com/diasYuri/agentflow/internal/tui/theme"
	"github.com/diasYuri/agentflow/internal/tui/views"
)

func (m *Model) daemonIndicator() string {
	switch m.daemonState.Status {
	case client.DaemonAvailable:
		return " ●"
	case client.DaemonUnavailable:
		return " ○"
	case client.DaemonRequiredMissing:
		return " ✗"
	default:
		return " ?"
	}
}

func isTerminalStatus(status string) bool {
	switch strings.ToLower(status) {
	case "success", "failed", "cancelled", "canceled", "timeout", "paused":
		return true
	default:
		return false
	}
}

func canControlStatus(status, action string) bool {
	s := strings.ToLower(status)
	switch action {
	case "cancel":
		return s == "running" || s == "created" || s == "paused" || s == "wait_approval"
	case "pause":
		return s == "running" || s == "created"
	case "resume":
		return s == "paused"
	}
	return false
}

func workflowMatchesRef(wf client.LocalWorkflow, ref string) bool {
	if wf.Path == ref || wf.Name == ref {
		return true
	}
	return filepath.Clean(wf.Path) == filepath.Clean(ref)
}

// bottomPanelHeight returns the height allocated to the optional bottom panel.
// Currently no route requests a bottom panel; this is reserved for future plans.
func (m *Model) bottomPanelHeight() int {
	return 0
}

// layout recalculates dimensions for all components based on current size.
func (m *Model) layout() {
	sidebarWidth := 0
	if m.width > 60 {
		sidebarWidth = 20
	}

	statusHeight := 1
	helpHeight := 1
	bpHeight := m.bottomPanelHeight()
	mainHeight := m.height - statusHeight - bpHeight - helpHeight
	if mainHeight < 0 {
		mainHeight = 0
	}

	m.sidebar.SetSize(sidebarWidth, mainHeight)
	m.statusBar.SetTitle("Agentflow — " + string(m.route) + m.daemonIndicator())

	mainWidth := m.width
	if sidebarWidth > 0 {
		mainWidth = m.width - sidebarWidth - 1 // gap for border
	}

	m.dashboard.SetSize(mainWidth, mainHeight)
	m.workflows.SetSize(mainWidth, mainHeight)
	m.runs.SetSize(mainWidth, mainHeight)
	m.logs.SetSize(mainWidth, mainHeight)
	m.artifacts.SetSize(mainWidth, mainHeight)
	m.settings.SetSize(mainWidth, mainHeight)
}

func (m *Model) updateDaemonPresentation() {
	m.statusBar.SetTitle("Agentflow — " + string(m.route) + m.daemonIndicator())
	m.dashboard.SetDaemonState(m.daemonState)
}

// setRoute changes the active route and updates dependent state.
// When switching to the workflows route, it sets loading and returns a command to list workflows.
func (m *Model) setRoute(r Route) tea.Cmd {
	prev := m.route
	m.route = r
	m.sidebar.SetActiveRoute(string(r))
	if r == RouteWorkflows && prev != RouteWorkflows {
		m.workflows.SetLoading(true)
		return listWorkflowsCmd(m.client)
	}
	if r == RouteArtifacts && prev != RouteArtifacts && m.selectedRunID != "" {
		return fetchRunArtifactsCmd(m.client, m.selectedRunID)
	}
	if r == RouteSettings && prev != RouteSettings {
		m.syncSettingsFields()
	}
	return nil
}

func (m *Model) syncSettingsFields() {
	fields := []views.SettingField{
		{Label: "Theme", Key: "theme", Value: string(m.settingsData.Theme), Options: []string{"auto", "dark", "light"}},
		{Label: "Mouse", Key: "mouse", IsBool: true, Bool: m.settingsData.Mouse},
		{Label: "Reduced Motion", Key: "reduced_motion", IsBool: true, Bool: m.settingsData.ReducedMotion},
		{Label: "Codex Path", Key: "codex_path", Value: m.settingsData.CodexPath},
		{Label: "Claude Path", Key: "claude_path", Value: m.settingsData.ClaudePath},
		{Label: "Pi Path", Key: "pi_path", Value: m.settingsData.PiPath},
		{Label: "Run Root", Key: "run_root", Value: m.settingsData.RunRoot},
	}
	m.settings.SetFields(fields)
	m.settings.SetChanged(false)
}

func (m *Model) saveSettings() tea.Cmd {
	fields := m.settings.Fields()
	for _, f := range fields {
		switch f.Key {
		case "theme":
			m.settingsData.Theme = theme.Mode(f.Value)
		case "mouse":
			m.settingsData.Mouse = f.Bool
		case "reduced_motion":
			m.settingsData.ReducedMotion = f.Bool
		case "codex_path":
			m.settingsData.CodexPath = f.Value
		case "claude_path":
			m.settingsData.ClaudePath = f.Value
		case "pi_path":
			m.settingsData.PiPath = f.Value
		case "run_root":
			m.settingsData.RunRoot = f.Value
		}
	}
	m.settings.SetChanged(false)
	m.theme = theme.Default(m.settingsData.Theme)
	m.anim = animation.NewConfig(m.settingsData.ReducedMotion)
	if err := SaveTUISettings(m.settingsData); err != nil {
		return func() tea.Msg { return nil }
	}
	return nil
}
