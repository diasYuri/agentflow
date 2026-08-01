package resource

import (
	"context"
	"fmt"
	"strings"

	core "github.com/diasYuri/agentflow/internal/core/resource"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type WorkspaceResolver interface {
	ResolveContext(context.Context, string, string) (coreworkspace.Context, error)
	ResolveProject(context.Context, string, string) (coreworkspace.Project, error)
}

type Resolver struct {
	workspaces WorkspaceResolver
}

func NewResolver(workspaces WorkspaceResolver) (*Resolver, error) {
	if workspaces == nil {
		return nil, fmt.Errorf("workspace resolver is required")
	}
	return &Resolver{workspaces: workspaces}, nil
}

func (r *Resolver) ResolveContext(ctx context.Context, workspaceSelector, projectSelector string) (coreworkspace.Context, error) {
	if r == nil || r.workspaces == nil {
		return coreworkspace.Context{}, fmt.Errorf("workspace resolver is not configured")
	}
	scope, err := r.workspaces.ResolveContext(ctx, workspaceSelector, projectSelector)
	if err != nil {
		return coreworkspace.Context{}, err
	}
	if err := scope.Validate(); err != nil {
		return coreworkspace.Context{}, fmt.Errorf("invalid resource context: %w", err)
	}
	return scope, nil
}

func (r *Resolver) ResolveOwner(ctx context.Context, owner core.Owner) (core.Owner, error) {
	if r == nil || r.workspaces == nil {
		return core.Owner{}, fmt.Errorf("workspace resolver is not configured")
	}
	if err := owner.Validate(); err != nil {
		return core.Owner{}, err
	}
	workspaceID := string(owner.Context().WorkspaceID)
	if strings.TrimSpace(string(owner.ProjectID)) == "" {
		scope, err := r.ResolveContext(ctx, workspaceID, "")
		if err != nil {
			return core.Owner{}, err
		}
		return core.Owner{WorkspaceID: scope.WorkspaceID}, nil
	}
	project, err := r.workspaces.ResolveProject(ctx, workspaceID, string(owner.ProjectID))
	if err != nil {
		return core.Owner{}, fmt.Errorf("resolve resource project: %w", err)
	}
	if project.WorkspaceID != owner.Context().WorkspaceID {
		return core.Owner{}, fmt.Errorf("project %q does not belong to workspace %q", project.ID, owner.Context().WorkspaceID)
	}
	return core.Owner{WorkspaceID: project.WorkspaceID, ProjectID: project.ID}, nil
}

func (r *Resolver) Resolve(ctx context.Context, kind core.Kind, id, name, workspaceSelector, projectSelector string) (core.Resource, error) {
	scope, err := r.ResolveContext(ctx, workspaceSelector, projectSelector)
	if err != nil {
		return core.Resource{}, err
	}
	item := core.Resource{
		ID:   strings.TrimSpace(id),
		Kind: kind,
		Name: strings.TrimSpace(name),
		Owner: core.Owner{
			WorkspaceID: scope.WorkspaceID,
			ProjectID:   scope.ProjectID,
		},
	}
	if err := item.Validate(); err != nil {
		return core.Resource{}, err
	}
	return item, nil
}
