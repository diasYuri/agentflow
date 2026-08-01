package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type IDGenerator func() string

type RemovalGuard interface {
	CanRemoveWorkspace(context.Context, coreworkspace.Workspace) error
	CanRemoveProject(context.Context, coreworkspace.Project) error
}

type Service struct {
	store  coreworkspace.Store
	newID  IDGenerator
	guards []RemovalGuard
}

func NewService(store coreworkspace.Store, newID IDGenerator, guards ...RemovalGuard) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("workspace store is required")
	}
	if newID == nil {
		newID = uuid.NewString
	}
	return &Service{store: store, newID: newID, guards: append([]RemovalGuard(nil), guards...)}, nil
}

func (s *Service) List(ctx context.Context) ([]coreworkspace.Workspace, error) {
	values, err := s.store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].ID == coreworkspace.DefaultWorkspaceID {
			return true
		}
		if values[j].ID == coreworkspace.DefaultWorkspaceID {
			return false
		}
		return values[i].Name < values[j].Name
	})
	return values, nil
}

func (s *Service) Add(ctx context.Context, name string) (coreworkspace.Workspace, error) {
	name = strings.TrimSpace(name)
	values, err := s.List(ctx)
	if err != nil {
		return coreworkspace.Workspace{}, err
	}
	for _, value := range values {
		if strings.EqualFold(value.Name, name) {
			return coreworkspace.Workspace{}, fmt.Errorf("workspace %q already exists", name)
		}
	}
	value, err := coreworkspace.NormalizeWorkspace(coreworkspace.Workspace{
		ID:   coreworkspace.WorkspaceID(s.newID()),
		Name: name,
	})
	if err != nil {
		return coreworkspace.Workspace{}, err
	}
	if err := s.store.SaveWorkspace(ctx, value); err != nil {
		return coreworkspace.Workspace{}, err
	}
	return value, nil
}

func (s *Service) Remove(ctx context.Context, selector string) error {
	value, err := s.Resolve(ctx, selector)
	if err != nil {
		return err
	}
	if value.ID == coreworkspace.DefaultWorkspaceID {
		return fmt.Errorf("default workspace cannot be removed")
	}
	projects, err := s.store.ListProjects(ctx, value.ID)
	if err != nil {
		return err
	}
	if len(projects) != 0 {
		return fmt.Errorf("workspace %q contains projects", value.Name)
	}
	for _, guard := range s.guards {
		if guard != nil {
			if err := guard.CanRemoveWorkspace(ctx, value); err != nil {
				return err
			}
		}
	}
	return s.store.DeleteWorkspace(ctx, value.ID)
}

func (s *Service) Resolve(ctx context.Context, selector string) (coreworkspace.Workspace, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = string(coreworkspace.DefaultWorkspaceID)
	}
	values, err := s.List(ctx)
	if err != nil {
		return coreworkspace.Workspace{}, err
	}
	for _, value := range values {
		if string(value.ID) == selector || strings.EqualFold(value.Name, selector) {
			return value, nil
		}
	}
	return coreworkspace.Workspace{}, fmt.Errorf("workspace %q not found", selector)
}

func (s *Service) ListProjects(ctx context.Context, workspaceSelector string) ([]coreworkspace.Project, error) {
	value, err := s.Resolve(ctx, workspaceSelector)
	if err != nil {
		return nil, err
	}
	projects, err := s.store.ListProjects(ctx, value.ID)
	if err != nil {
		return nil, err
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	return projects, nil
}

func (s *Service) AddProject(ctx context.Context, workspaceSelector, name, path string) (coreworkspace.Project, error) {
	value, err := s.Resolve(ctx, workspaceSelector)
	if err != nil {
		return coreworkspace.Project{}, err
	}
	projects, err := s.store.ListProjects(ctx, value.ID)
	if err != nil {
		return coreworkspace.Project{}, err
	}
	name = strings.TrimSpace(name)
	if strings.TrimSpace(path) == "" {
		return coreworkspace.Project{}, fmt.Errorf("project path is required")
	}
	for _, project := range projects {
		if strings.EqualFold(project.Name, name) {
			return coreworkspace.Project{}, fmt.Errorf("project %q already exists", name)
		}
	}
	absPath, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return coreworkspace.Project{}, fmt.Errorf("resolve project path %q: %w", path, err)
	}
	project, err := coreworkspace.NormalizeProject(coreworkspace.Project{
		ID:          coreworkspace.ProjectID(s.newID()),
		WorkspaceID: value.ID,
		Name:        name,
		Path:        filepath.Clean(absPath),
	})
	if err != nil {
		return coreworkspace.Project{}, err
	}
	projects = append(projects, project)
	if err := s.store.SaveProjects(ctx, value.ID, projects); err != nil {
		return coreworkspace.Project{}, err
	}
	return project, nil
}

func (s *Service) RemoveProject(ctx context.Context, workspaceSelector, selector string) error {
	value, err := s.Resolve(ctx, workspaceSelector)
	if err != nil {
		return err
	}
	projects, err := s.store.ListProjects(ctx, value.ID)
	if err != nil {
		return err
	}
	index, err := projectIndex(projects, selector)
	if err != nil {
		return err
	}
	for _, guard := range s.guards {
		if guard != nil {
			if err := guard.CanRemoveProject(ctx, projects[index]); err != nil {
				return err
			}
		}
	}
	filtered := make([]coreworkspace.Project, 0, len(projects)-1)
	filtered = append(filtered, projects[:index]...)
	filtered = append(filtered, projects[index+1:]...)
	return s.store.SaveProjects(ctx, value.ID, filtered)
}

func (s *Service) ResolveProject(ctx context.Context, workspaceSelector, selector string) (coreworkspace.Project, error) {
	projects, err := s.ListProjects(ctx, workspaceSelector)
	if err != nil {
		return coreworkspace.Project{}, err
	}
	index, err := projectIndex(projects, selector)
	if err != nil {
		return coreworkspace.Project{}, err
	}
	return projects[index], nil
}

func projectIndex(projects []coreworkspace.Project, selector string) (int, error) {
	selector = strings.TrimSpace(selector)
	for index, project := range projects {
		if string(project.ID) == selector {
			return index, nil
		}
	}
	for index, project := range projects {
		if project.Name == selector {
			return index, nil
		}
	}
	index := -1
	for candidate, project := range projects {
		if !strings.EqualFold(project.Name, selector) {
			continue
		}
		if index >= 0 {
			return -1, fmt.Errorf("project %q is ambiguous; use its ID", selector)
		}
		index = candidate
	}
	if index < 0 {
		return -1, fmt.Errorf("project %q not found", selector)
	}
	return index, nil
}

func (s *Service) ResolveContext(ctx context.Context, workspaceSelector, projectSelector string) (coreworkspace.Context, error) {
	value, err := s.Resolve(ctx, workspaceSelector)
	if err != nil {
		return coreworkspace.Context{}, err
	}
	scope := coreworkspace.Context{WorkspaceID: value.ID}
	if strings.TrimSpace(projectSelector) == "" {
		return scope, nil
	}
	project, err := s.ResolveProject(ctx, string(value.ID), projectSelector)
	if err != nil {
		return coreworkspace.Context{}, err
	}
	scope.ProjectID = project.ID
	scope.ProjectName = project.Name
	scope.Root = project.Path
	return scope, nil
}
