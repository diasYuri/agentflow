package workspace

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type WorkspaceID string

type ProjectID string

const DefaultWorkspaceID WorkspaceID = "default"

type Workspace struct {
	ID   WorkspaceID `json:"id"`
	Name string      `json:"name"`
}

type Repository struct {
	Root string `json:"root"`
	VCS  string `json:"vcs,omitempty"`
}

type Project struct {
	ID          ProjectID   `json:"id"`
	WorkspaceID WorkspaceID `json:"workspace_id"`
	Name        string      `json:"name"`
	Path        string      `json:"path"`
	Repository  Repository  `json:"repository,omitempty"`
	Active      bool        `json:"-"`
}

type Context struct {
	WorkspaceID WorkspaceID `json:"workspace_id"`
	ProjectID   ProjectID   `json:"project_id,omitempty"`
	ProjectName string      `json:"project_name,omitempty"`
	Root        string      `json:"root,omitempty"`
}

type Store interface {
	ListWorkspaces(ctx context.Context) ([]Workspace, error)
	SaveWorkspace(ctx context.Context, value Workspace) error
	DeleteWorkspace(ctx context.Context, id WorkspaceID) error
	ListProjects(ctx context.Context, workspaceID WorkspaceID) ([]Project, error)
	SaveProjects(ctx context.Context, workspaceID WorkspaceID, projects []Project) error
}

func NormalizeWorkspace(value Workspace) (Workspace, error) {
	value.ID = WorkspaceID(strings.TrimSpace(string(value.ID)))
	value.Name = strings.TrimSpace(value.Name)
	if value.ID == "" {
		return Workspace{}, fmt.Errorf("workspace id is required")
	}
	if value.Name == "" {
		return Workspace{}, fmt.Errorf("workspace name is required")
	}
	if strings.ContainsAny(string(value.ID), `/\`) {
		return Workspace{}, fmt.Errorf("workspace id %q cannot contain path separators", value.ID)
	}
	if value.ID != DefaultWorkspaceID {
		if _, err := uuid.Parse(string(value.ID)); err != nil {
			return Workspace{}, fmt.Errorf("workspace id %q must be a UUID", value.ID)
		}
	}
	if strings.ContainsAny(value.Name, `/\`) {
		return Workspace{}, fmt.Errorf("workspace name %q cannot contain path separators", value.Name)
	}
	return value, nil
}

func NormalizeProject(value Project) (Project, error) {
	value.ID = ProjectID(strings.TrimSpace(string(value.ID)))
	value.WorkspaceID = WorkspaceID(strings.TrimSpace(string(value.WorkspaceID)))
	value.Name = strings.TrimSpace(value.Name)
	value.Path = strings.TrimSpace(value.Path)
	if value.Repository.Root == "" {
		value.Repository.Root = value.Path
	}
	if value.Path == "" {
		value.Path = value.Repository.Root
	}
	if value.Repository.VCS == "" {
		value.Repository.VCS = "git"
	}
	if value.ID == "" {
		return Project{}, fmt.Errorf("project id is required")
	}
	if _, err := uuid.Parse(string(value.ID)); err != nil && !isLegacyProjectID(value.ID) {
		return Project{}, fmt.Errorf("project id %q must be a UUID", value.ID)
	}
	if value.WorkspaceID == "" {
		return Project{}, fmt.Errorf("workspace id is required")
	}
	if value.Name == "" {
		return Project{}, fmt.Errorf("project name is required")
	}
	if strings.ContainsAny(value.Name, `/\`) {
		return Project{}, fmt.Errorf("project name %q cannot contain path separators", value.Name)
	}
	if value.Path == "" {
		return Project{}, fmt.Errorf("project path is required")
	}
	return value, nil
}

func isLegacyProjectID(id ProjectID) bool {
	value := strings.TrimPrefix(string(id), "legacy-")
	if len(value) != 16 {
		return false
	}
	for _, char := range value {
		if !strings.ContainsRune("0123456789abcdef", char) {
			return false
		}
	}
	return true
}

func (c Context) Normalize() Context {
	c.WorkspaceID = WorkspaceID(strings.TrimSpace(string(c.WorkspaceID)))
	c.ProjectID = ProjectID(strings.TrimSpace(string(c.ProjectID)))
	c.ProjectName = strings.TrimSpace(c.ProjectName)
	c.Root = strings.TrimSpace(c.Root)
	if c.WorkspaceID == "" {
		c.WorkspaceID = DefaultWorkspaceID
	}
	return c
}

// Validate checks the identity snapshot carried across an application
// boundary. Callers that support legacy requests should Normalize first; new
// boundaries should reject malformed identities before they perform I/O.
func (c Context) Validate() error {
	c = c.Normalize()
	if _, err := NormalizeWorkspace(Workspace{ID: c.WorkspaceID, Name: "workspace"}); err != nil {
		return err
	}
	if c.ProjectID != "" {
		if _, err := uuid.Parse(string(c.ProjectID)); err != nil && !isLegacyProjectID(c.ProjectID) {
			return fmt.Errorf("project id %q must be a UUID", c.ProjectID)
		}
	}
	if strings.ContainsAny(c.ProjectName, `/\\`) {
		return fmt.Errorf("project name %q cannot contain path separators", c.ProjectName)
	}
	return nil
}
