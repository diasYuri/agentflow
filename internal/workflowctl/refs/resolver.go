// Package refs resolves workflow references against an optional project context.
package refs

import (
	"strings"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

// ProjectResolver resolves a project name to a project with a filesystem path.
type ProjectResolver interface {
	Resolve(name string) (app.Project, error)
}

// Resolver resolves workflow references against an optional project context.
type Resolver struct {
	projects ProjectResolver
}

// NewResolver creates a Resolver backed by the given project resolver.
func NewResolver(projects ProjectResolver) *Resolver {
	return &Resolver{projects: projects}
}

// Resolve turns a workflow reference into an absolute or project-qualified path.
// When projectName is empty or the reference already looks like a file path,
// the reference is returned unchanged. Otherwise the project is resolved and
// the reference is looked up inside the project's workflow directory.
func (r *Resolver) Resolve(workflowRef, projectName string) (string, error) {
	projectName = strings.TrimSpace(projectName)
	if projectName == "" || paths.IsWorkflowPath(workflowRef) {
		return workflowRef, nil
	}
	project, err := r.projects.Resolve(projectName)
	if err != nil {
		return "", err
	}
	return app.ResolveWorkflowRef(app.Project{Name: project.Name, Path: project.Path}, workflowRef)
}
