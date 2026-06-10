package app

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/client"
	"github.com/diasYuri/agentflow/internal/tui/theme"
)

func TestShouldRecalculateLayoutWhenWindowSizeMessageArrives(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})

	_, cmd := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if m.width != 120 || m.height != 40 {
		t.Fatalf("expected size 120x40, got %dx%d", m.width, m.height)
	}
	if got := m.dashboard.View(m.theme); strings.Contains(got, "Loading...") {
		t.Fatal("expected dashboard layout to be initialized")
	}
	if got := m.runs.View(m.theme); strings.Contains(got, "Loading...") {
		t.Fatal("expected runs layout to be initialized")
	}
	if got := m.artifacts.View(m.theme); strings.Contains(got, "Loading...") {
		t.Fatal("expected artifacts layout to be initialized")
	}
}

func TestShouldHandleRouteShortcutKeysAndQuit(t *testing.T) {
	tests := []struct {
		name         string
		key          string
		setup        func(*Model)
		wantRoute    Route
		wantCmd      bool
		wantSettings bool
	}{
		{
			name:      "should_keep_dashboard_when_previous_route_is_pressed_from_dashboard",
			key:       "[",
			wantRoute: RouteDashboard,
		},
		{
			name:      "should_move_to_workflows_when_next_route_is_pressed",
			key:       "]",
			wantRoute: RouteWorkflows,
			wantCmd:   true,
		},
		{
			name:      "should_jump_to_dashboard_when_number_one_is_pressed",
			key:       "1",
			wantRoute: RouteDashboard,
		},
		{
			name:      "should_jump_to_workflows_when_number_two_is_pressed",
			key:       "2",
			wantRoute: RouteWorkflows,
			wantCmd:   true,
		},
		{
			name:      "should_jump_to_runs_when_number_three_is_pressed",
			key:       "3",
			wantRoute: RouteRuns,
		},
		{
			name:      "should_jump_to_logs_when_number_four_is_pressed",
			key:       "4",
			wantRoute: RouteLogs,
		},
		{
			name:      "should_jump_to_artifacts_when_number_five_is_pressed",
			key:       "5",
			setup:     func(m *Model) { m.selectedRunID = "r1" },
			wantRoute: RouteArtifacts,
			wantCmd:   true,
		},
		{
			name:         "should_jump_to_settings_when_number_six_is_pressed",
			key:          "6",
			wantRoute:    RouteSettings,
			wantSettings: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel(Options{Theme: theme.ModeDark})
			if tt.setup != nil {
				tt.setup(m)
			}

			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tt.key)})
			if tt.wantCmd && cmd == nil {
				t.Fatalf("expected command for key %q", tt.key)
			}
			if !tt.wantCmd && cmd != nil {
				t.Fatalf("expected no command for key %q, got %T", tt.key, cmd)
			}
			if m.route != tt.wantRoute {
				t.Fatalf("expected route %s, got %s", tt.wantRoute, m.route)
			}
			if tt.wantSettings && len(m.settings.Fields()) == 0 {
				t.Fatal("expected settings fields to be synced")
			}
		})
	}

	t.Run("should_return_quit_command_when_quit_key_is_pressed", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
		if cmd == nil {
			t.Fatal("expected quit command")
		}
		if m.route != RouteDashboard {
			t.Fatalf("expected route to stay dashboard, got %s", m.route)
		}
	})
}

func TestShouldHandleDaemonAndListMessagesWhenTheySucceed(t *testing.T) {
	t.Run("should_refresh_title_and_dashboard_state_when_daemon_status_changes", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		_, cmd := m.Update(DaemonStatusMsg{State: client.DaemonState{Status: client.DaemonAvailable}})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
		statusBar := m.statusBar.View(m.theme, 80)
		if !strings.Contains(statusBar, "Agentflow") || !strings.Contains(statusBar, "dashboard") {
			t.Fatalf("expected status bar to reflect the current route, got %q", statusBar)
		}
		dashboard := m.dashboard.View(m.theme)
		if !strings.Contains(dashboard, "online") {
			t.Fatalf("expected dashboard to receive daemon state, got %q", dashboard)
		}
	})

	t.Run("should_update_dashboard_runs_when_runs_list_message_succeeds", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		runs := []client.RunSummary{
			{ID: "r1", Workflow: "wf-1"},
			{ID: "r2", Workflow: "wf-2"},
		}
		_, cmd := m.Update(RunsListMsg{Runs: runs})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
		if len(m.runsList) != len(runs) {
			t.Fatalf("expected %d runs, got %d", len(runs), len(m.runsList))
		}
		selected, ok := m.dashboard.SelectedRun()
		if !ok || selected.ID != "r1" {
			t.Fatalf("expected dashboard selection to follow the updated list, got %#v", selected)
		}
	})
}

func TestShouldStoreWorkflowValidationResultsWhenValidationMessagesArrive(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})
	m.width = 100
	m.height = 30
	m.layout()
	m.workflows.SetWorkflows([]client.LocalWorkflow{{Name: "wf", Path: "/tmp/wf.yaml"}})
	m.workflows.SelectByIndex(0)

	_, cmd := m.Update(WorkflowValidateMsg{Ref: "/tmp/wf.yaml"})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if view := m.workflows.View(m.theme); !strings.Contains(view, "✓ Valid") {
		t.Fatalf("expected successful validation to be visible, got %q", view)
	}

	_, cmd = m.Update(WorkflowValidateMsg{Ref: "/tmp/wf.yaml", Err: errors.New("invalid yaml")})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if view := m.workflows.View(m.theme); !strings.Contains(view, "✗ Invalid") {
		t.Fatalf("expected validation error to be visible, got %q", view)
	}
}

func TestShouldKeepRunLogsWithinCacheLimitWhenBatchFitsInMemory(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
	lines := make([]string, maxCachedLogLines)
	for i := range lines {
		lines[i] = "line"
	}

	_, cmd := m.Update(RunLogsMsg{RunID: "r1", Lines: lines})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if len(m.runLogs) != maxCachedLogLines {
		t.Fatalf("expected %d cached lines, got %d", maxCachedLogLines, len(m.runLogs))
	}
	if m.runLogs[0] != "line" || m.runLogs[len(m.runLogs)-1] != "line" {
		t.Fatalf("expected run logs to remain intact, got %#v", m.runLogs)
	}
}

func TestShouldTrimRunEventsWhenBatchExceedsCacheLimit(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
	m.polling[tickRunEvents] = true
	events := make([]client.EventLine, maxCachedEvents+3)
	for i := range events {
		events[i] = client.EventLine{Cursor: i + 1, Type: "event"}
	}

	_, cmd := m.Update(RunEventsMsg{
		RunID: "r1",
		Batch: client.EventBatch{
			Events:     events,
			NextCursor: 123,
			HasMore:    true,
		},
	})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if len(m.runEvents) != maxCachedEvents {
		t.Fatalf("expected %d cached events, got %d", maxCachedEvents, len(m.runEvents))
	}
	if got := m.runEvents[0].Cursor; got != 4 {
		t.Fatalf("expected oldest cached cursor 4, got %d", got)
	}
	if got := m.runEvents[len(m.runEvents)-1].Cursor; got != maxCachedEvents+3 {
		t.Fatalf("expected newest cached cursor %d, got %d", maxCachedEvents+3, got)
	}
	if got := m.runEventCursors["r1"]; got != 123 {
		t.Fatalf("expected next cursor 123, got %d", got)
	}
	if !m.polling[tickRunEvents] {
		t.Fatal("expected run-events polling to remain enabled when more batches exist")
	}
}

func TestShouldIgnoreDashboardEnterWhenNoRunIsSelected(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})
	m.width = 100
	m.height = 30
	m.layout()

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if m.route != RouteDashboard {
		t.Fatalf("expected route to stay dashboard, got %s", m.route)
	}
}

func TestShouldLeaveWorkflowSelectionUnsetWhenSelectedReferenceDoesNotMatchAnyWorkflow(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark, Workflow: "/tmp/missing.yaml"})
	_, cmd := m.Update(WorkflowsListMsg{Workflows: []client.LocalWorkflow{
		{Name: "one", Path: "/tmp/one.yaml"},
		{Name: "two", Path: "/tmp/two.yaml"},
	}})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if _, ok := m.workflows.SelectedWorkflow(); ok {
		t.Fatal("expected no workflow to be selected when no workflow matches the requested ref")
	}
}

func TestShouldIgnoreMouseReleaseWhenButtonOrActionDoNotMatch(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark, Mouse: true})
	m.width = 100
	m.height = 30
	m.layout()
	m.route = RouteDashboard
	m.zoneManager.Mark("sidebar_workflows", "workflows")

	_, cmd := m.Update(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonRight,
		Action: tea.MouseActionRelease,
	})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if m.route != RouteDashboard {
		t.Fatalf("expected route to stay dashboard, got %s", m.route)
	}

	_, cmd = m.Update(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if cmd != nil {
		t.Fatalf("expected no command, got %T", cmd)
	}
	if m.route != RouteDashboard {
		t.Fatalf("expected route to stay dashboard, got %s", m.route)
	}
}
