package local

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestStoreLoadsLegacyProjectsIntoDefaultWorkspace(t *testing.T) {
	root := t.TempDir()
	data, err := json.Marshal([]map[string]string{{"name": "demo", "path": filepath.Join(root, "demo")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "projects.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	store := New(root)
	projects, err := store.ListProjects(context.Background(), coreworkspace.DefaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].ID == "" || projects[0].WorkspaceID != coreworkspace.DefaultWorkspaceID {
		t.Fatalf("unexpected projects: %#v", projects)
	}
}

func TestStoreNamespacesNonDefaultProjects(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	project := coreworkspace.Project{
		ID:          "a154fa55-d68f-44f9-9497-c3111640a18f",
		WorkspaceID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73",
		Name:        "demo",
		Path:        filepath.Join(root, "demo"),
	}
	if err := store.SaveProjects(context.Background(), project.WorkspaceID, []coreworkspace.Project{project}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "workspaces", string(project.WorkspaceID), "projects.json")); err != nil {
		t.Fatal(err)
	}
	defaultProjects, err := store.ListProjects(context.Background(), coreworkspace.DefaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(defaultProjects) != 0 {
		t.Fatalf("unexpected default projects: %#v", defaultProjects)
	}
}
