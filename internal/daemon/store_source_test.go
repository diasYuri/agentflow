package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

// TestSQLiteRunStorePersistsSource verifies that the new
// `source` column is added by the migration, defaults to
// "workflow" for legacy rows, and round-trips correctly for
// goal-sourced rows.
func TestSQLiteRunStorePersistsSource(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	startedAt := time.Date(2024, 6, 11, 10, 0, 0, 0, time.UTC)
	goal := WorkflowRun{
		ID:        "goal-1",
		Workflow:  "generated",
		RunDir:    filepath.Join(dir, "runs", "dynamic", "goal-1"),
		Status:    corerun.RunRunning,
		StartedAt: startedAt,
		Source:    corerun.SourceGoal,
	}
	if err := store.UpsertRun(context.Background(), goal); err != nil {
		t.Fatal(err)
	}
	legacy := WorkflowRun{
		ID:        "legacy-1",
		Workflow:  "wf",
		RunDir:    filepath.Join(dir, "runs", "legacy-1"),
		Status:    corerun.RunSuccess,
		StartedAt: startedAt.Add(-time.Hour),
		// No Source set → should default to SourceWorkflow.
	}
	if err := store.UpsertRun(context.Background(), legacy); err != nil {
		t.Fatal(err)
	}

	runs, err := store.LoadRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(runs))
	}

	var goalRun, legacyRun *WorkflowRun
	for i := range runs {
		switch runs[i].ID {
		case "goal-1":
			goalRun = &runs[i]
		case "legacy-1":
			legacyRun = &runs[i]
		}
	}
	if goalRun == nil {
		t.Fatal("goal-1 not loaded")
	}
	if goalRun.Source != corerun.SourceGoal {
		t.Errorf("goal-1 Source = %q, want %q", goalRun.Source, corerun.SourceGoal)
	}
	if legacyRun == nil {
		t.Fatal("legacy-1 not loaded")
	}
	if legacyRun.Source != corerun.SourceWorkflow {
		t.Errorf("legacy-1 Source = %q, want %q (default)", legacyRun.Source, corerun.SourceWorkflow)
	}
}
