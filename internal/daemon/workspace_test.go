package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerNamespacesRunDirectoriesByWorkspace(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(Config{RunRoot: filepath.Join(root, "runs")}, nil, nil)
	run, err := manager.StartWorkflow(RunWorkflowRequest{
		WorkflowRef: "demo",
		WorkspaceID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73",
		ProjectID:   "a154fa55-d68f-44f9-9497-c3111640a18f",
		ProjectName: "demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantRoot := filepath.Join(root, "workspaces", run.WorkspaceID, "runs")
	if filepath.Dir(run.RunDir) != wantRoot {
		t.Fatalf("run dir %q is outside workspace root %q", run.RunDir, wantRoot)
	}
	if run.Request == nil || run.Request.WorkspaceID != run.WorkspaceID || run.Request.ProjectID != run.ProjectID {
		t.Fatalf("workspace context was not persisted in request: %#v", run.Request)
	}
}

func TestSQLiteRunStoreBackfillsAndIndexesWorkspace(t *testing.T) {
	ctx := context.Background()
	store, err := OpenSQLiteRunStore(ctx, filepath.Join(t.TempDir(), "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.UpsertRun(ctx, WorkflowRun{
		ID:        "legacy",
		Workflow:  "demo",
		RunDir:    t.TempDir(),
		Status:    "success",
		StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	runs, err := store.LoadRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].WorkspaceID != "default" {
		t.Fatalf("legacy run was not backfilled: %#v", runs)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM sqlite_master
WHERE type = 'index' AND name IN ('idx_workflow_runs_workspace_started', 'idx_workflow_runs_workspace_status')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("workspace indexes=%d", count)
	}
}
