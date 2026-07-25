// Package refs resolves workflow references against an optional project context.
package refs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

// ProjectResolver resolves a project name to a project with a filesystem path.
type ProjectResolver interface {
	Resolve(name string) (coreworkspace.Project, error)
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
	return resolveWorkflowRef(project, workflowRef)
}

func resolveWorkflowRef(project coreworkspace.Project, workflowRef string) (string, error) {
	workflowRef = strings.TrimSpace(workflowRef)
	if workflowRef == "" {
		return "", fmt.Errorf("workflow ref is required")
	}
	if paths.IsWorkflowPath(workflowRef) {
		return workflowRef, nil
	}
	base := filepath.Join(project.Path, ".agentflow", "workflows")
	if filepath.Ext(workflowRef) != "" {
		candidate := filepath.Join(base, workflowRef)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		return "", fmt.Errorf("workflow %q not found in project %q", workflowRef, project.Name)
	}
	for _, ext := range []string{".yaml", ".yml"} {
		candidate := filepath.Join(base, workflowRef+ext)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("workflow %q not found in project %q", workflowRef, project.Name)
}
