package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteRunStoreShouldLoadWorkflowDefinitionsInSortOrder(t *testing.T) {
	dir := testTempDir(t)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	ctx := context.Background()
	rows := []struct {
		id        string
		name      string
		specJSON  string
		createdAt string
		updatedAt string
	}{
		{id: "def-c", name: "c", specJSON: `{"version":"1","name":"c","nodes":[{"id":"ok","kind":"noop"}]}`, createdAt: "2024-02-20T16:00:00Z", updatedAt: "2024-02-20T17:00:00Z"},
		{id: "def-b", name: "b", specJSON: `{"version":"1","name":"b","nodes":[{"id":"ok","kind":"noop"}]}`, createdAt: "2024-02-20T16:00:00Z", updatedAt: "2024-02-20T16:00:00Z"},
		{id: "def-a", name: "a", specJSON: `{"version":"1","name":"a","nodes":[{"id":"ok","kind":"noop"}]}`, createdAt: "2024-02-20T15:00:00Z", updatedAt: "2024-02-20T16:00:00Z"},
		{id: "def-d", name: "d", specJSON: `{"version":"1","name":"d","nodes":[{"id":"ok","kind":"noop"}]}`, createdAt: "2024-02-20T15:00:00Z", updatedAt: "2024-02-20T16:00:00Z"},
	}
	for _, row := range rows {
		if _, err := store.db.ExecContext(ctx, `INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, row.id, row.name, row.specJSON, row.createdAt, row.updatedAt); err != nil {
			t.Fatal(err)
		}
	}

	defs, err := store.LoadWorkflowDefinitions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != len(rows) {
		t.Fatalf("expected %d definitions, got %d", len(rows), len(defs))
	}
	if got, want := []string{defs[0].ID, defs[1].ID, defs[2].ID, defs[3].ID}, []string{"def-c", "def-b", "def-a", "def-d"}; !equalStrings(got, want) {
		t.Fatalf("expected ordered ids %v, got %v", want, got)
	}
	if defs[0].CreatedAt != (time.Date(2024, 2, 20, 16, 0, 0, 0, time.UTC)) || defs[0].UpdatedAt != (time.Date(2024, 2, 20, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected timestamps on first definition: %#v", defs[0])
	}
}

func TestSQLiteRunStoreShouldReturnEmptyWorkflowDefinitionsWhenTableIsEmpty(t *testing.T) {
	dir := testTempDir(t)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	defs, err := store.LoadWorkflowDefinitions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != 0 {
		t.Fatalf("expected no workflow definitions, got %#v", defs)
	}
}

func TestSQLiteRunStoreShouldIgnoreInvalidOptionalJSONAndEmptyTimestampFields(t *testing.T) {
	dir := testTempDir(t)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})

	startedAt := time.Date(2024, 2, 20, 15, 4, 5, 123456789, time.UTC)
	if _, err := store.db.ExecContext(context.Background(), `INSERT INTO workflow_runs (
	id, workflow, run_dir, status, started_at, finished_at, error, current_step, completed_steps, pending_steps, total_steps,
	terminal_error, failure_reason, recent_events, paused_at, approval_at, pause_reason, approval_node_id, approval_message,
	resume_count, request_json, tag, priority, queued_at, resume_queued
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"run-1",
		"alpha",
		filepath.Join(dir, "runs", "run-1"),
		"success",
		startedAt.Format(time.RFC3339Nano),
		"",
		nil,
		nil,
		"not-json",
		"also-not-json",
		int64(4),
		nil,
		nil,
		"still-not-json",
		"",
		"",
		nil,
		nil,
		nil,
		nil,
		"not-json",
		nil,
		nil,
		"",
		int64(0),
	); err != nil {
		t.Fatal(err)
	}

	runs, err := store.LoadRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected one run, got %#v", runs)
	}
	run := runs[0]
	if run.ID != "run-1" || run.Workflow != "alpha" || run.Status != "success" {
		t.Fatalf("unexpected run identity fields: %#v", run)
	}
	if !run.StartedAt.Equal(startedAt) {
		t.Fatalf("expected started_at to round-trip, got %v", run.StartedAt)
	}
	if !run.FinishedAt.IsZero() || !run.PausedAt.IsZero() || !run.ApprovalAt.IsZero() || !run.QueuedAt.IsZero() {
		t.Fatalf("expected empty timestamp fields to stay zero, got %#v", run)
	}
	if run.Error != "" || run.CurrentStep != "" || run.TerminalError != "" || run.FailureReason != "" {
		t.Fatalf("expected empty nullable strings to stay empty, got %#v", run)
	}
	if run.TotalSteps != 4 || run.ResumeCount != 0 || run.Priority != 0 || run.ResumeQueued {
		t.Fatalf("expected numeric fields to round-trip, got %#v", run)
	}
	if run.Request != nil {
		t.Fatalf("expected invalid request JSON to be ignored, got %#v", run.Request)
	}
	if run.CompletedSteps != nil || run.PendingSteps != nil || run.RecentEvents != nil {
		t.Fatalf("expected invalid JSON arrays to be ignored, got %#v", run)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
