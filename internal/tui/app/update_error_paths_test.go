package app

import (
	"errors"
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/client"
	"github.com/diasYuri/agentflow/internal/tui/theme"
)

func TestShouldIgnoreErroredMessagesWithoutMutatingCachedState(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark, Run: "r1"})
	m.selectedRunID = "r1"
	m.polling[tickRunEvents] = true
	m.runDetail = client.RunSummary{ID: "keep-detail", Status: "running"}
	m.runLogs = []string{"keep-log"}
	m.runEvents = []client.EventLine{{Type: "keep-event"}}
	m.runEventCursors["r1"] = 7
	m.runArtifacts = []client.ArtifactSummary{{ID: "keep-artifact"}}
	m.runNodes = []client.NodeSummary{{NodeID: "keep-node"}}
	m.runPlan = client.PlanSummary{WorkflowName: "keep-plan"}
	m.runsList = []client.RunSummary{{ID: "keep-run"}}
	m.polling[tickRunDetail] = true
	m.polling[tickRunLogs] = true

	tests := []struct {
		name  string
		msg   tea.Msg
		check func(*testing.T, *Model)
	}{
		{
			name: "should_ignore_run_detail_errors",
			msg:  RunDetailMsg{RunID: "r1", Err: errors.New("boom"), Run: client.RunSummary{ID: "replace-detail", Status: "failed"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if m.runDetail.ID != "keep-detail" {
					t.Fatalf("expected run detail to stay unchanged, got %#v", m.runDetail)
				}
			},
		},
		{
			name: "should_ignore_run_logs_errors",
			msg:  RunLogsMsg{RunID: "r1", Err: errors.New("boom"), Lines: []string{"replace-log"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runLogs, []string{"keep-log"}) {
					t.Fatalf("expected logs to stay unchanged, got %#v", m.runLogs)
				}
			},
		},
		{
			name: "should_ignore_run_events_errors",
			msg: RunEventsMsg{RunID: "r1", Err: errors.New("boom"), Batch: client.EventBatch{
				Events:     []client.EventLine{{Type: "replace-event"}},
				NextCursor: 99,
				HasMore:    false,
			}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runEvents, []client.EventLine{{Type: "keep-event"}}) {
					t.Fatalf("expected events to stay unchanged, got %#v", m.runEvents)
				}
				if m.runEventCursors["r1"] != 7 {
					t.Fatalf("expected event cursor to stay 7, got %d", m.runEventCursors["r1"])
				}
				if !m.polling[tickRunEvents] {
					t.Fatal("expected event polling to stay enabled")
				}
			},
		},
		{
			name: "should_ignore_run_artifacts_errors",
			msg:  RunArtifactsMsg{RunID: "r1", Err: errors.New("boom"), Artifacts: []client.ArtifactSummary{{ID: "replace-artifact"}}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runArtifacts, []client.ArtifactSummary{{ID: "keep-artifact"}}) {
					t.Fatalf("expected artifacts to stay unchanged, got %#v", m.runArtifacts)
				}
			},
		},
		{
			name: "should_ignore_run_nodes_errors",
			msg:  RunNodesMsg{RunID: "r1", Err: errors.New("boom"), Nodes: []client.NodeSummary{{NodeID: "replace-node"}}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runNodes, []client.NodeSummary{{NodeID: "keep-node"}}) {
					t.Fatalf("expected nodes to stay unchanged, got %#v", m.runNodes)
				}
			},
		},
		{
			name: "should_ignore_run_plan_errors",
			msg:  RunPlanMsg{RunID: "r1", Err: errors.New("boom"), Plan: client.PlanSummary{WorkflowName: "replace-plan"}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if m.runPlan.WorkflowName != "keep-plan" {
					t.Fatalf("expected plan to stay unchanged, got %#v", m.runPlan)
				}
			},
		},
		{
			name: "should_ignore_runs_list_errors",
			msg:  RunsListMsg{Err: errors.New("boom"), Runs: []client.RunSummary{{ID: "replace-run"}}},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !reflect.DeepEqual(m.runsList, []client.RunSummary{{ID: "keep-run"}}) {
					t.Fatalf("expected runs list to stay unchanged, got %#v", m.runsList)
				}
			},
		},
		{
			name: "should_ignore_control_errors",
			msg:  ControlMsg{RunID: "r1", Err: errors.New("boom"), Action: "cancel"},
			check: func(t *testing.T, m *Model) {
				t.Helper()
				if !m.polling[tickRunEvents] {
					t.Fatal("expected event polling to stay unchanged")
				}
				if !m.polling[tickRunDetail] || !m.polling[tickRunLogs] {
					t.Fatal("expected run polling flags to stay unchanged")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, cmd := m.Update(tt.msg)
			if cmd != nil {
				t.Fatalf("expected no command, got %T", cmd)
			}
			tt.check(t, m)
		})
	}
}

func TestShouldNotFetchArtifactsWhenNoRunIsSelectedOnArtifactsRoute(t *testing.T) {
	m := NewModel(Options{Theme: theme.ModeDark})
	m.width = 100
	m.height = 30
	m.layout()
	m.route = RouteArtifacts
	m.artifacts.SetArtifacts([]client.ArtifactSummary{{ID: "a1", Name: "file.txt"}})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if cmd != nil {
		t.Fatalf("expected no command when no run is selected, got %T", cmd)
	}
	if m.route != RouteArtifacts {
		t.Fatalf("expected route to stay artifacts, got %s", m.route)
	}
}
