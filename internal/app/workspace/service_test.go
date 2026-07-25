package workspace

import (
	"context"
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type memoryStore struct {
	workspaces []coreworkspace.Workspace
	projects   map[coreworkspace.WorkspaceID][]coreworkspace.Project
}

func (m *memoryStore) ListWorkspaces(context.Context) ([]coreworkspace.Workspace, error) {
	return append([]coreworkspace.Workspace(nil), m.workspaces...), nil
}

func (m *memoryStore) SaveWorkspace(_ context.Context, value coreworkspace.Workspace) error {
	m.workspaces = append(m.workspaces, value)
	return nil
}

func (m *memoryStore) DeleteWorkspace(_ context.Context, id coreworkspace.WorkspaceID) error {
	out := m.workspaces[:0]
	for _, value := range m.workspaces {
		if value.ID != id {
			out = append(out, value)
		}
	}
	m.workspaces = out
	return nil
}

func (m *memoryStore) ListProjects(_ context.Context, id coreworkspace.WorkspaceID) ([]coreworkspace.Project, error) {
	return append([]coreworkspace.Project(nil), m.projects[id]...), nil
}

func (m *memoryStore) SaveProjects(_ context.Context, id coreworkspace.WorkspaceID, values []coreworkspace.Project) error {
	m.projects[id] = append([]coreworkspace.Project(nil), values...)
	return nil
}

func TestServiceIsolatesProjectsByWorkspace(t *testing.T) {
	store := &memoryStore{
		workspaces: []coreworkspace.Workspace{{ID: coreworkspace.DefaultWorkspaceID, Name: "Default"}},
		projects:   map[coreworkspace.WorkspaceID][]coreworkspace.Project{},
	}
	ids := []string{
		"4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73",
		"a154fa55-d68f-44f9-9497-c3111640a18f",
		"111274c4-30e2-4f0a-81c8-967c6193029c",
	}
	service, err := NewService(store, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	if err != nil {
		t.Fatal(err)
	}
	team, err := service.Add(context.Background(), "Team")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddProject(context.Background(), "default", "demo", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddProject(context.Background(), string(team.ID), "demo", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defaultProjects, err := service.ListProjects(context.Background(), "default")
	if err != nil {
		t.Fatal(err)
	}
	teamProjects, err := service.ListProjects(context.Background(), string(team.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(defaultProjects) != 1 || len(teamProjects) != 1 || defaultProjects[0].ID == teamProjects[0].ID {
		t.Fatalf("projects were not isolated: %#v %#v", defaultProjects, teamProjects)
	}
}
