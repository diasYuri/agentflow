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

type removalGuardStub struct {
	workspaceErr error
	projectErr   error
}

func (s removalGuardStub) CanRemoveWorkspace(context.Context, coreworkspace.Workspace) error {
	return s.workspaceErr
}

func (s removalGuardStub) CanRemoveProject(context.Context, coreworkspace.Project) error {
	return s.projectErr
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

func TestServiceProtectsRemovalWhenResourcesAreRetained(t *testing.T) {
	store := &memoryStore{
		workspaces: []coreworkspace.Workspace{
			{ID: coreworkspace.DefaultWorkspaceID, Name: "Default"},
			{ID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73", Name: "Team"},
		},
		projects: map[coreworkspace.WorkspaceID][]coreworkspace.Project{
			"4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73": {{ID: "a154fa55-d68f-44f9-9497-c3111640a18f", WorkspaceID: "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73", Name: "app", Path: t.TempDir()}},
		},
	}
	service, err := NewService(store, nil, removalGuardStub{projectErr: context.Canceled})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveProject(context.Background(), "Team", "app"); err != context.Canceled {
		t.Fatalf("expected project removal to be protected, got %v", err)
	}
	if len(store.projects["4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73"]) != 1 {
		t.Fatal("protected project must remain registered")
	}
}

func TestServiceRemovesOnlyExactCaseMatchFromLegacyProjectCollision(t *testing.T) {
	workspaceID := coreworkspace.WorkspaceID("4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73")
	store := &memoryStore{
		workspaces: []coreworkspace.Workspace{{ID: workspaceID, Name: "Team"}},
		projects: map[coreworkspace.WorkspaceID][]coreworkspace.Project{
			workspaceID: {
				{ID: "a154fa55-d68f-44f9-9497-c3111640a18f", WorkspaceID: workspaceID, Name: "App", Path: t.TempDir()},
				{ID: "111274c4-30e2-4f0a-81c8-967c6193029c", WorkspaceID: workspaceID, Name: "app", Path: t.TempDir()},
			},
		},
	}
	service, err := NewService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveProject(context.Background(), "Team", "app"); err != nil {
		t.Fatalf("remove exact-case project: %v", err)
	}
	projects := store.projects[workspaceID]
	if len(projects) != 1 || projects[0].Name != "App" {
		t.Fatalf("unexpected remaining projects: %#v", projects)
	}
}
