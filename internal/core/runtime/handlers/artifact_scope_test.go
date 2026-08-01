package handlers

import (
	"context"
	"testing"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestSaveScopedArtifactPersistsRunWorkspaceAndProjectOwner(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := &Executor{svc: Services{Runs: repo}}
	state := &ExecutionState{
		runID: "run-1",
		workspace: coreworkspace.Context{
			WorkspaceID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73",
			ProjectID:   "a154fa55-d68f-44f9-9497-c3111640a18f",
		},
	}
	if err := executor.saveScopedArtifact(context.Background(), state, corerun.Artifact{ID: "result", Name: "result"}, []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if len(repo.savedArtifacts) != 1 {
		t.Fatalf("expected one artifact, got %#v", repo.savedArtifacts)
	}
	artifact := repo.savedArtifacts[0].art
	if artifact.RunID != state.runID || artifact.WorkspaceID != string(state.workspace.WorkspaceID) || artifact.ProjectID != string(state.workspace.ProjectID) {
		t.Fatalf("unexpected artifact owner: %#v", artifact)
	}
}
