package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/client"
	"github.com/diasYuri/agentflow/internal/tui/theme"
	"github.com/diasYuri/agentflow/internal/tui/views"
	zone "github.com/lrstanley/bubblezone"
)

func laidOutModel(opts Options, width, height int) *Model {
	m := NewModel(opts)
	m.width = width
	m.height = height
	m.layout()
	return m
}

func waitForZone(t *testing.T, zm *zone.Manager, id string) *zone.ZoneInfo {
	t.Helper()

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if zi := zm.Get(id); zi != nil {
			return zi
		}
		time.Sleep(1 * time.Millisecond)
	}
	t.Fatalf("expected zone %s to be registered", id)
	return nil
}

func TestShouldHandleDaemonStatusWhenDaemonCheckChanges(t *testing.T) {
	tests := []struct {
		name     string
		opts     Options
		msg      DaemonStatusMsg
		want     client.DaemonStatus
		wantQuit bool
	}{
		{
			name: "should_store_available_status_when_daemon_is_running",
			msg:  DaemonStatusMsg{State: client.DaemonState{Status: client.DaemonAvailable}},
			want: client.DaemonAvailable,
		},
		{
			name: "should_store_unavailable_status_when_daemon_is_optional_and_missing",
			msg:  DaemonStatusMsg{Err: client.ErrDaemonUnavailable},
			want: client.DaemonUnavailable,
		},
		{
			name:     "should_quit_when_daemon_is_required_and_missing",
			opts:     Options{Daemon: true},
			msg:      DaemonStatusMsg{Err: client.ErrDaemonUnavailable},
			want:     client.DaemonRequiredMissing,
			wantQuit: true,
		},
		{
			name: "should_store_unknown_status_when_daemon_error_is_not_unavailable",
			msg:  DaemonStatusMsg{Err: errors.New("boom")},
			want: client.DaemonUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel(tt.opts)
			_, cmd := m.Update(tt.msg)
			if tt.wantQuit {
				if cmd == nil {
					t.Fatal("expected quit command")
				}
			} else if cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
			if m.daemonState.Status != tt.want {
				t.Fatalf("expected daemon status %s, got %s", tt.want, m.daemonState.Status)
			}
		})
	}
}

func TestShouldReturnExpectedDaemonIndicatorsForDaemonStates(t *testing.T) {
	tests := []struct {
		status client.DaemonStatus
		want   string
	}{
		{client.DaemonAvailable, " ●"},
		{client.DaemonUnavailable, " ○"},
		{client.DaemonRequiredMissing, " ✗"},
		{client.DaemonUnknown, " ?"},
	}

	m := NewModel(Options{Theme: theme.ModeDark})
	for _, tt := range tests {
		m.daemonState.Status = tt.status
		if got := m.daemonIndicator(); got != tt.want {
			t.Fatalf("status %s: expected %q, got %q", tt.status, tt.want, got)
		}
	}
}

func TestShouldReturnExpectedControlStatusResultsForActions(t *testing.T) {
	tests := []struct {
		status string
		action string
		want   bool
	}{
		{"running", "cancel", true},
		{"created", "cancel", true},
		{"paused", "cancel", true},
		{"wait_approval", "cancel", true},
		{"failed", "cancel", false},
		{"running", "pause", true},
		{"created", "pause", true},
		{"paused", "pause", false},
		{"paused", "resume", true},
		{"running", "resume", false},
		{"running", "unknown", false},
	}

	for _, tt := range tests {
		if got := canControlStatus(tt.status, tt.action); got != tt.want {
			t.Fatalf("status %q action %q: expected %v, got %v", tt.status, tt.action, tt.want, got)
		}
	}
}

func TestShouldIgnoreStaleRunMessagesWhenRunIDDoesNotMatchSelectedRun(t *testing.T) {
	tests := []struct {
		name  string
		msg   tea.Msg
		check func(*testing.T, *Model)
	}{
		{
			name: "should_ignore_stale_run_detail_messages",
			msg:  RunDetailMsg{RunID: "r2", Run: client.RunSummary{ID: "r2", Status: "running"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if m.runDetail.ID != "keep" {
					t.Fatalf("expected run detail to stay unchanged, got %q", m.runDetail.ID)
				}
			},
		},
		{
			name: "should_ignore_stale_run_logs_messages",
			msg:  RunLogsMsg{RunID: "r2", Lines: []string{"new"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runLogs, []string{"keep"}) {
					t.Fatalf("expected logs to stay unchanged, got %#v", m.runLogs)
				}
			},
		},
		{
			name: "should_ignore_stale_run_events_messages",
			msg: RunEventsMsg{RunID: "r2", Batch: client.EventBatch{
				Events:     []client.EventLine{{Type: "new"}},
				NextCursor: 2,
				HasMore:    false,
			}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if len(m.runEvents) != 1 || m.runEvents[0].Type != "keep" {
					t.Fatalf("expected events to stay unchanged, got %#v", m.runEvents)
				}
			},
		},
		{
			name: "should_ignore_stale_run_artifacts_messages",
			msg:  RunArtifactsMsg{RunID: "r2", Artifacts: []client.ArtifactSummary{{ID: "new"}}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runArtifacts, []client.ArtifactSummary{{ID: "keep"}}) {
					t.Fatalf("expected artifacts to stay unchanged, got %#v", m.runArtifacts)
				}
			},
		},
		{
			name: "should_ignore_stale_run_nodes_messages",
			msg:  RunNodesMsg{RunID: "r2", Nodes: []client.NodeSummary{{NodeID: "new"}}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runNodes, []client.NodeSummary{{NodeID: "keep"}}) {
					t.Fatalf("expected nodes to stay unchanged, got %#v", m.runNodes)
				}
			},
		},
		{
			name: "should_ignore_stale_run_plan_messages",
			msg:  RunPlanMsg{RunID: "r2", Plan: client.PlanSummary{WorkflowName: "new"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if m.runPlan.WorkflowName != "keep" {
					t.Fatalf("expected plan to stay unchanged, got %#v", m.runPlan)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
			m.runDetail = client.RunSummary{ID: "keep"}
			m.runLogs = []string{"keep"}
			m.runEvents = []client.EventLine{{Type: "keep"}}
			m.runArtifacts = []client.ArtifactSummary{{ID: "keep"}}
			m.runNodes = []client.NodeSummary{{NodeID: "keep"}}
			m.runPlan = client.PlanSummary{WorkflowName: "keep"}

			_, cmd := m.Update(tt.msg)
			if cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
			tt.check(t, m)
		})
	}
}

func TestShouldApplyRunMessagesWhenRunIDMatchesSelectedRun(t *testing.T) {
	t.Run("should_cache_matching_run_detail_messages", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		_, cmd := m.Update(RunDetailMsg{RunID: "r1", Run: client.RunSummary{ID: "r1", Status: "running"}})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
		if m.runDetail.ID != "r1" || m.runDetail.Status != "running" {
			t.Fatalf("expected run detail to be cached, got %#v", m.runDetail)
		}
	})

	t.Run("should_trim_run_logs_when_log_batch_exceeds_cache_limit", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		lines := make([]string, maxCachedLogLines+1)
		for i := range lines {
			lines[i] = "line"
		}
		_, _ = m.Update(RunLogsMsg{RunID: "r1", Lines: lines})
		if len(m.runLogs) != maxCachedLogLines {
			t.Fatalf("expected %d cached lines, got %d", maxCachedLogLines, len(m.runLogs))
		}
	})

	t.Run("should_keep_run_event_polling_enabled_when_more_batches_exist", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		m.polling[tickRunEvents] = true
		_, _ = m.Update(RunEventsMsg{RunID: "r1", Batch: client.EventBatch{
			Events:     []client.EventLine{{Cursor: 1, Type: "start"}},
			NextCursor: 2,
			HasMore:    true,
		}})
		if !m.polling[tickRunEvents] {
			t.Fatal("expected run-events polling to continue")
		}
		if m.runEventCursors["r1"] != 2 {
			t.Fatalf("expected cursor 2, got %d", m.runEventCursors["r1"])
		}
	})

	t.Run("should_stop_run_event_polling_when_batch_is_complete", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		m.polling[tickRunEvents] = true
		_, _ = m.Update(RunEventsMsg{RunID: "r1", Batch: client.EventBatch{
			Events:     []client.EventLine{{Cursor: 1, Type: "start"}},
			NextCursor: 2,
			HasMore:    false,
		}})
		if m.polling[tickRunEvents] {
			t.Fatal("expected run-events polling to stop")
		}
	})

	t.Run("should_cache_artifacts_nodes_and_plan_for_matching_run", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		_, _ = m.Update(RunArtifactsMsg{RunID: "r1", Artifacts: []client.ArtifactSummary{{ID: "a1"}}})
		_, _ = m.Update(RunNodesMsg{RunID: "r1", Nodes: []client.NodeSummary{{NodeID: "n1"}}})
		_, _ = m.Update(RunPlanMsg{RunID: "r1", Plan: client.PlanSummary{WorkflowName: "p1"}})
		if !reflect.DeepEqual(m.runArtifacts, []client.ArtifactSummary{{ID: "a1"}}) {
			t.Fatalf("expected artifacts to be cached, got %#v", m.runArtifacts)
		}
		if !reflect.DeepEqual(m.runNodes, []client.NodeSummary{{NodeID: "n1"}}) {
			t.Fatalf("expected nodes to be cached, got %#v", m.runNodes)
		}
		if m.runPlan.WorkflowName != "p1" {
			t.Fatalf("expected plan to be cached, got %#v", m.runPlan)
		}
	})
}

func TestShouldSetArtifactPreviewForArtifactMessages(t *testing.T) {
	t.Run("should_set_preview_when_artifact_fetch_succeeds", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		_, _ = m.Update(ArtifactMsg{Artifact: client.ArtifactSummary{ID: "a1", Content: "hello"}})
		art, err := m.artifacts.Preview()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if art.ID != "a1" {
			t.Fatalf("expected artifact a1, got %#v", art)
		}
	})

	t.Run("should_store_preview_error_when_artifact_fetch_fails", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		_, _ = m.Update(ArtifactMsg{Err: errors.New("boom")})
		if _, err := m.artifacts.Preview(); err == nil {
			t.Fatal("expected preview error")
		}
	})
}

func TestShouldHandleRunRouteControlsAndConfirmations(t *testing.T) {
	t.Run("should_set_confirming_state_for_allowed_actions", func(t *testing.T) {
		tests := []struct {
			status string
			key    string
			want   string
		}{
			{"running", "c", "cancel"},
			{"created", "c", "cancel"},
			{"paused", "c", "cancel"},
			{"wait_approval", "c", "cancel"},
			{"running", "p", "pause"},
			{"created", "p", "pause"},
			{"paused", "r", "resume"},
		}
		for _, tt := range tests {
			m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
			m.width = 100
			m.height = 30
			m.layout()
			m.runDetail = client.RunSummary{ID: "r1", Status: tt.status}
			_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tt.key)})
			if m.runs.Confirming() != tt.want {
				t.Fatalf("status %q key %q: expected confirming %q, got %q", tt.status, tt.key, tt.want, m.runs.Confirming())
			}
		}
	})

	t.Run("should_ignore_run_actions_when_status_is_not_allowed", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		m.width = 100
		m.height = 30
		m.layout()
		m.runDetail = client.RunSummary{ID: "r1", Status: "success"}
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
		if m.runs.Confirming() != "" {
			t.Fatalf("expected no confirmation, got %q", m.runs.Confirming())
		}
	})

	t.Run("should_run_control_command_when_confirmation_is_accepted", func(t *testing.T) {
		tests := []struct {
			name       string
			confirming string
			wantAction string
		}{
			{"should_cancel_run_when_cancel_confirmation_is_accepted", "cancel", "cancel"},
			{"should_pause_run_when_pause_confirmation_is_accepted", "pause", "pause"},
			{"should_resume_run_when_resume_confirmation_is_accepted", "resume", "resume"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				called := false
				fake := &client.FakeClient{
					CancelRunFunc: func(ctx context.Context, runID string) error {
						called = true
						return nil
					},
					PauseRunFunc: func(ctx context.Context, runID string) error {
						called = true
						return nil
					},
					ResumeRunFunc: func(ctx context.Context, runID string) error {
						called = true
						return nil
					},
				}
				m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
				m.client = fake
				m.width = 100
				m.height = 30
				m.layout()
				m.route = RouteRuns
				m.selectedRunID = "r1"
				m.runDetail = client.RunSummary{ID: "r1", Status: "running"}
				m.runs.SetConfirming(tt.confirming)
				_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
				if cmd == nil {
					t.Fatal("expected control command")
				}
				if m.runs.Confirming() != "" {
					t.Fatal("expected confirmation to be cleared")
				}
				msg := cmd()
				control, ok := msg.(ControlMsg)
				if !ok || control.Action != tt.wantAction {
					t.Fatalf("expected control action %q, got %#v", tt.wantAction, msg)
				}
				if !called {
					t.Fatal("expected client control method to be called")
				}
			})
		}
	})

	t.Run("should_clear_confirmation_on_n_or_esc_and_leave_other_keys_untouched", func(t *testing.T) {
		for _, key := range []string{"n", "esc", "x"} {
			m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
			m.width = 100
			m.height = 30
			m.layout()
			m.route = RouteRuns
			m.selectedRunID = "r1"
			m.runDetail = client.RunSummary{ID: "r1", Status: "running"}
			m.runs.SetConfirming("cancel")
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
			if key == "x" {
				if cmd != nil {
					t.Fatalf("expected no command for key %q", key)
				}
				if m.runs.Confirming() != "cancel" {
					t.Fatalf("expected confirmation to stay open for key %q", key)
				}
				continue
			}
			if cmd != nil {
				t.Fatalf("expected no command for key %q", key)
			}
			if m.runs.Confirming() != "" {
				t.Fatalf("expected confirmation to clear for key %q", key)
			}
		}
	})
}

func TestShouldHandleControlMessagesWhenARunIsSelected(t *testing.T) {
	t.Run("should_start_run_polling_when_control_message_succeeds", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		m.selectedRunID = "r1"
		m.runEventCursors["r1"] = 8
		_, cmd := m.Update(ControlMsg{RunID: "r1", Action: "cancel"})
		if cmd == nil {
			t.Fatal("expected batch command")
		}
		if !m.polling[tickRunDetail] || !m.polling[tickRunLogs] || !m.polling[tickRunEvents] {
			t.Fatal("expected run polling to be enabled")
		}
	})

	t.Run("should_ignore_control_messages_when_no_run_is_selected", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		_, cmd := m.Update(ControlMsg{Action: "cancel"})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
	})
}

func TestShouldHandleWorkflowRoutesAndListing(t *testing.T) {
	t.Run("should_select_workflow_by_cleaned_path_when_workflow_list_matches", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Workflow: "/tmp/../tmp/wf.yaml"})
		_, _ = m.Update(WorkflowsListMsg{Workflows: []client.LocalWorkflow{
			{Name: "other", Path: "/tmp/other.yaml"},
			{Name: "wf", Path: "/tmp/wf.yaml"},
		}})
		selected, ok := m.workflows.SelectedWorkflow()
		if !ok || selected.Path != "/tmp/wf.yaml" {
			t.Fatalf("expected selected workflow /tmp/wf.yaml, got %#v", selected)
		}
	})

	t.Run("should_run_workflow_actions_only_when_a_workflow_is_selected", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteWorkflows
		m.workflows.SetWorkflows([]client.LocalWorkflow{{Name: "wf", Path: "/tmp/wf.yaml"}})
		for _, key := range []string{"v", "g", "d"} {
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
			if cmd != nil {
				t.Fatalf("expected no command for key %q without a selected workflow", key)
			}
		}
		m.workflows.SelectByIndex(0)
		for _, key := range []string{"v", "g", "d"} {
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
			if cmd == nil {
				t.Fatalf("expected command for key %q with a selected workflow", key)
			}
		}
	})
}

func TestShouldStoreValidationErrorsForWorkflowValidationMessages(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})
	_, _ = m.Update(WorkflowValidateMsg{Ref: "/tmp/wf.yaml", Err: errors.New("invalid yaml")})
	if !m.workflows.HasValidationResult("/tmp/wf.yaml") {
		t.Fatal("expected validation result to be recorded")
	}
}

func TestShouldToggleHelpAndOpenSelectedRunsFromDashboard(t *testing.T) {
	t.Run("should_toggle_help_when_help_key_is_pressed", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
		if !m.showHelp {
			t.Fatal("expected help to be shown")
		}
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		if m.showHelp {
			t.Fatal("expected help to be hidden again")
		}
	})

	t.Run("should_open_selected_run_from_dashboard_when_enter_is_pressed", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		m.dashboard.SetRuns([]client.RunSummary{{ID: "r1", Workflow: "wf"}})
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
		if cmd == nil {
			t.Fatal("expected run switch command")
		}
		if m.route != RouteRuns {
			t.Fatalf("expected route runs, got %s", m.route)
		}
		if m.selectedRunID != "r1" {
			t.Fatalf("expected selected run r1, got %s", m.selectedRunID)
		}
	})
}

func TestShouldHandleArtifactRoutesMouseAndDefaultDispatch(t *testing.T) {
	t.Run("should_fetch_artifact_preview_when_enter_is_pressed_with_a_selected_artifact", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteArtifacts
		m.artifacts.SetArtifacts([]client.ArtifactSummary{{ID: "a1", Name: "file.txt"}})
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
		if cmd == nil {
			t.Fatal("expected artifact fetch command")
		}
	})

	t.Run("should_ignore_enter_when_no_artifact_is_selected", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteArtifacts
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
	})

	t.Run("should_switch_routes_on_sidebar_mouse_release", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark, Mouse: true})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteDashboard
		m.zoneManager.Mark("sidebar_workflows", "x")
		_ = m.zoneManager.Scan(m.zoneManager.Mark("sidebar_workflows", "x"))
		zi := waitForZone(t, m.zoneManager, "sidebar_workflows")
		_, cmd := m.Update(tea.MouseMsg{X: zi.StartX, Y: zi.StartY, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
		if m.route != RouteWorkflows {
			t.Fatalf("expected route workflows, got %s", m.route)
		}
		if cmd == nil {
			t.Fatal("expected route change command")
		}
	})

	t.Run("should_ignore_mouse_events_when_disabled_or_without_a_zone_manager", func(t *testing.T) {
		t.Run("should_ignore_mouse_when_disabled", func(t *testing.T) {
			m := NewModel(Options{Theme: theme.ModeDark, Mouse: false})
			m.width = 100
			m.height = 30
			m.layout()
			_, cmd := m.Update(tea.MouseMsg{X: 0, Y: 0, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
			if cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
		})

		t.Run("should_ignore_mouse_when_zone_manager_is_missing", func(t *testing.T) {
			m := NewModel(Options{Theme: theme.ModeDark, Mouse: true})
			m.zoneManager = nil
			_, cmd := m.Update(tea.MouseMsg{X: 0, Y: 0, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
			if cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
		})
	})

	t.Run("should_dispatch_unknown_key_messages_to_the_current_view", func(t *testing.T) {
		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
		if cmd != nil {
			t.Fatalf("expected no command, got %T", cmd)
		}
		if m.route != RouteDashboard {
			t.Fatalf("expected route to stay dashboard, got %s", m.route)
		}
	})
}

func TestShouldHandleTickMessagesAcrossAllPollingStates(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(*Model)
		msg     tickMsg
		wantCmd bool
		wantRun bool
	}{
		{
			name:    "should_poll_daemon_status_when_daemon_tick_is_enabled",
			setup:   func(m *Model) { m.polling[tickDaemon] = true },
			msg:     tickMsg{kind: tickDaemon},
			wantCmd: true,
		},
		{
			name:    "should_poll_runs_when_runs_tick_is_enabled",
			setup:   func(m *Model) { m.polling[tickRuns] = true },
			msg:     tickMsg{kind: tickRuns},
			wantCmd: true,
		},
		{
			name:    "should_stop_run_detail_polling_when_no_run_is_selected",
			setup:   func(m *Model) { m.polling[tickRunDetail] = true },
			msg:     tickMsg{kind: tickRunDetail},
			wantRun: false,
		},
		{
			name: "should_stop_run_detail_polling_when_run_is_terminal",
			setup: func(m *Model) {
				m.polling[tickRunDetail] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "success"
			},
			msg:     tickMsg{kind: tickRunDetail},
			wantRun: false,
		},
		{
			name: "should_continue_run_detail_polling_when_run_is_active",
			setup: func(m *Model) {
				m.polling[tickRunDetail] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "running"
			},
			msg:     tickMsg{kind: tickRunDetail},
			wantCmd: true,
			wantRun: true,
		},
		{
			name:    "should_stop_run_events_polling_when_no_run_is_selected",
			setup:   func(m *Model) { m.polling[tickRunEvents] = true },
			msg:     tickMsg{kind: tickRunEvents},
			wantRun: false,
		},
		{
			name: "should_stop_run_events_polling_when_run_is_terminal",
			setup: func(m *Model) {
				m.polling[tickRunEvents] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "failed"
			},
			msg:     tickMsg{kind: tickRunEvents},
			wantCmd: true,
			wantRun: false,
		},
		{
			name: "should_continue_run_events_polling_when_run_is_active",
			setup: func(m *Model) {
				m.polling[tickRunEvents] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "running"
				m.runEventCursors["r1"] = 17
			},
			msg:     tickMsg{kind: tickRunEvents},
			wantCmd: true,
			wantRun: true,
		},
		{
			name:    "should_stop_run_logs_polling_when_no_run_is_selected",
			setup:   func(m *Model) { m.polling[tickRunLogs] = true },
			msg:     tickMsg{kind: tickRunLogs},
			wantRun: false,
		},
		{
			name: "should_stop_run_logs_polling_when_run_is_terminal",
			setup: func(m *Model) {
				m.polling[tickRunLogs] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "cancelled"
			},
			msg:     tickMsg{kind: tickRunLogs},
			wantRun: false,
		},
		{
			name: "should_continue_run_logs_polling_when_run_is_active",
			setup: func(m *Model) {
				m.polling[tickRunLogs] = true
				m.selectedRunID = "r1"
				m.runDetail.Status = "running"
			},
			msg:     tickMsg{kind: tickRunLogs},
			wantCmd: true,
			wantRun: true,
		},
		{
			name:  "should_return_nil_for_unknown_tick_kinds",
			setup: func(m *Model) { m.polling[tickKind(99)] = true },
			msg:   tickMsg{kind: tickKind(99)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewModel(Options{Theme: theme.ModeDark})
			tt.setup(m)
			_, cmd := m.Update(tt.msg)
			if tt.wantCmd && cmd == nil {
				t.Fatal("expected command")
			}
			if !tt.wantCmd && cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
			if tt.wantRun && !m.polling[tt.msg.kind] {
				t.Fatalf("expected polling for %v to remain enabled", tt.msg.kind)
			}
		})
	}
}

func TestShouldPersistSettingsAndHandleSaveErrors(t *testing.T) {
	t.Run("should_save_all_settings_fields_and_persist_them", func(t *testing.T) {
		root := t.TempDir()
		origRoot := defaultAgentFlowRoot
		defaultAgentFlowRoot = func() string { return root }
		defer func() { defaultAgentFlowRoot = origRoot }()

		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteSettings
		m.settings.SetFields([]views.SettingField{
			{Key: "theme", Value: string(theme.ModeLight)},
			{Key: "mouse", Bool: false, IsBool: true},
			{Key: "reduced_motion", Bool: true, IsBool: true},
			{Key: "codex_path", Value: "/bin/codex"},
			{Key: "claude_path", Value: "/bin/claude"},
			{Key: "pi_path", Value: "/bin/pi"},
			{Key: "run_root", Value: "/tmp/runs"},
		})

		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
		if cmd != nil {
			t.Fatalf("expected no command when saving succeeds, got %T", cmd)
		}
		if m.settingsData.Theme != theme.ModeLight || m.settingsData.Mouse || !m.settingsData.ReducedMotion {
			t.Fatalf("unexpected settings data: %#v", m.settingsData)
		}
		if m.theme.Mode != theme.ModeLight {
			t.Fatalf("expected theme to update to light, got %s", m.theme.Mode)
		}
		if !m.anim.Instant() {
			t.Fatal("expected reduced motion to update animation config")
		}
		loaded := LoadTUISettings()
		if !reflect.DeepEqual(loaded, m.settingsData) {
			t.Fatalf("expected persisted settings to match, got %#v", loaded)
		}
	})

	t.Run("should_return_noop_command_when_persisting_settings_fails", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "readonly")
		if err := os.MkdirAll(root, 0o555); err != nil {
			t.Fatalf("failed to create readonly dir: %v", err)
		}
		origRoot := defaultAgentFlowRoot
		defaultAgentFlowRoot = func() string { return root }
		defer func() { defaultAgentFlowRoot = origRoot }()

		m := NewModel(Options{Theme: theme.ModeDark})
		m.width = 100
		m.height = 30
		m.layout()
		m.route = RouteSettings
		m.settings.SetFields([]views.SettingField{{Key: "theme", Value: string(theme.ModeDark)}})

		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
		if cmd == nil {
			t.Fatal("expected noop command when save fails")
		}
		if msg := cmd(); msg != nil {
			t.Fatalf("expected noop command to return nil, got %#v", msg)
		}
	})
}

func TestShouldClampLayoutForShortScreens(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})
	m.width = 50
	m.height = 1
	m.layout()
	if got := m.View(); got == "" {
		t.Fatal("expected layout to render something")
	}
}
