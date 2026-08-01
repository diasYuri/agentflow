package resource

import (
	"context"
	"strings"
	"testing"

	core "github.com/diasYuri/agentflow/internal/core/resource"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const (
	workspaceID = coreworkspace.WorkspaceID("4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73")
	projectID   = coreworkspace.ProjectID("a154fa55-d68f-44f9-9497-c3111640a18f")
)

type fakeWorkspaces struct {
	project coreworkspace.Project
}

func (f fakeWorkspaces) ResolveContext(_ context.Context, workspace, project string) (coreworkspace.Context, error) {
	if workspace != "team" || (project != "" && project != "app") {
		return coreworkspace.Context{}, coreworkspaceErr("not found")
	}
	scope := coreworkspace.Context{WorkspaceID: workspaceID}
	if project != "" {
		scope.ProjectID = f.project.ID
		scope.ProjectName = f.project.Name
	}
	return scope, nil
}

func (f fakeWorkspaces) ResolveProject(_ context.Context, workspace, project string) (coreworkspace.Project, error) {
	if workspace != string(workspaceID) || project != string(f.project.ID) {
		return coreworkspace.Project{}, coreworkspaceErr("not found")
	}
	return f.project, nil
}

type coreworkspaceErr string

func (e coreworkspaceErr) Error() string { return string(e) }

func TestResolverResolvesOnlyOwnersInSelectedWorkspace(t *testing.T) {
	resolver, err := NewResolver(fakeWorkspaces{project: coreworkspace.Project{ID: projectID, WorkspaceID: workspaceID, Name: "app"}})
	if err != nil {
		t.Fatal(err)
	}
	item, err := resolver.Resolve(context.Background(), core.KindRepository, "repo-1", "origin", "team", "app")
	if err != nil {
		t.Fatal(err)
	}
	if item.Owner.WorkspaceID != workspaceID || item.Owner.ProjectID != projectID {
		t.Fatalf("unexpected owner: %#v", item.Owner)
	}
	if _, err := resolver.Resolve(context.Background(), core.KindRepository, "repo-1", "origin", "team", ""); err == nil || !strings.Contains(err.Error(), "cannot be workspace-scoped") {
		t.Fatalf("expected project scope error, got %v", err)
	}
	if _, err := resolver.ResolveOwner(context.Background(), core.Owner{WorkspaceID: workspaceID, ProjectID: coreworkspace.ProjectID("111274c4-30e2-4f0a-81c8-967c6193029c")}); err == nil {
		t.Fatal("expected cross-workspace project lookup to fail")
	}
}
