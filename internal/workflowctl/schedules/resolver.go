package schedules

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

// ResolveWorkflowRef resolves a workflow reference to an absolute file path.
// It handles absolute paths, relative file paths, and named workflow lookups
// within a project workflow directory.
func ResolveWorkflowRef(ctx context.Context, workflowRef, projectPath string) (string, error) {
	workflowRef = strings.TrimSpace(workflowRef)
	if workflowRef == "" {
		return "", fmt.Errorf("workflow_ref is required")
	}
	if paths.IsWorkflowPath(workflowRef) {
		abs, err := filepath.Abs(workflowRef)
		if err != nil {
			return "", fmt.Errorf("resolve workflow path %q: %w", workflowRef, err)
		}
		return filepath.Clean(abs), nil
	}
	projectPath = strings.TrimSpace(projectPath)
	roots := []string{}
	if projectPath != "" {
		roots = append(roots, filepath.Join(projectPath, ".agentflow", "workflows"))
	}
	repo := yamlrepo.NewWorkflowRepository(roots...)
	_, sourcePath, err := repo.Load(ctx, workflowRef)
	if err != nil {
		return "", fmt.Errorf("resolve workflow %q: %w", workflowRef, err)
	}
	return filepath.Clean(sourcePath), nil
}

// ResolveWorkingDir resolves a working directory string to an absolute path.
// An empty input returns an empty output.
func ResolveWorkingDir(workingDir string) (string, error) {
	workingDir = strings.TrimSpace(workingDir)
	if workingDir == "" {
		return "", nil
	}
	if filepath.IsAbs(workingDir) {
		return filepath.Clean(workingDir), nil
	}
	abs, err := filepath.Abs(workingDir)
	if err != nil {
		return "", fmt.Errorf("resolve working dir %q: %w", workingDir, err)
	}
	return filepath.Clean(abs), nil
}
