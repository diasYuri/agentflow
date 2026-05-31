// Package paths provides shared utilities for path resolution, binary discovery,
// and workflow path detection used by the CLI, daemon, and agent channel.
package paths

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// IsWorkflowPath reports whether ref looks like a filesystem path to a workflow
// file. It accepts .yaml, .yml, and .json extensions. A ref is considered a path
// when it has a qualifying extension and either contains a path separator, is
// absolute, or refers to an existing file.
func IsWorkflowPath(ref string) bool {
	ext := strings.ToLower(filepath.Ext(ref))
	if ext != ".yaml" && ext != ".yml" && ext != ".json" {
		return false
	}
	if strings.Contains(ref, string(filepath.Separator)) || filepath.IsAbs(ref) {
		return true
	}
	if _, err := os.Stat(ref); err == nil {
		return true
	}
	return false
}

// IsWorkflowDefinitionFile reports whether name has a workflow definition
// extension (.yaml or .yml).
func IsWorkflowDefinitionFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml":
		return true
	default:
		return false
	}
}

// ResolveAbsolute resolves a relative path to an absolute, cleaned path.
// Empty paths are returned unchanged.
func ResolveAbsolute(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", path, err)
	}
	return abs, nil
}

// ResolveWorkflowRef resolves a workflow reference within a project directory.
// If workflowRef is already a workflow path, it is returned as-is. Otherwise,
// the function searches the project's .agentflow/workflows directory.
func ResolveWorkflowRef(projectPath, workflowRef string) (string, error) {
	workflowRef = strings.TrimSpace(workflowRef)
	if workflowRef == "" {
		return "", fmt.Errorf("workflow ref is required")
	}
	if IsWorkflowPath(workflowRef) {
		return workflowRef, nil
	}

	base := filepath.Join(projectPath, ".agentflow", "workflows")
	if filepath.Ext(workflowRef) != "" {
		candidate := filepath.Join(base, workflowRef)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		return "", fmt.Errorf("workflow %q not found in project", workflowRef)
	}

	for _, ext := range []string{".yaml", ".yml"} {
		candidate := filepath.Join(base, workflowRef+ext)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("workflow %q not found in project", workflowRef)
}

// FindBinary searches for an executable binary in this order:
//  1. Environment variable override (envVar)
//  2. PATH lookup (name)
//  3. Directory of the current executable (name)
func FindBinary(name, envVar string) (string, error) {
	if envVar != "" {
		if path := os.Getenv(envVar); path != "" {
			return path, nil
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	self, err := os.Executable()
	if err == nil {
		candidate := filepath.Join(filepath.Dir(self), name)
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s binary not found in PATH; build it with go build ./cmd/%s", name, name)
}

// DefinitionRoot describes a directory that may contain workflow definitions.
type DefinitionRoot struct {
	Path   string
	Source string
}

// DefinitionRoots builds a list of candidate workflow definition directories.
//
// When projectPath is non-empty, it adds projectPath/.agentflow/workflows.
// When cwd is non-empty, it adds cwd/.agentflow/workflows (local) and
// cwd/samples/workflows (samples) if it exists.
// When home is non-empty, it adds home/.agentflow/workflows (global).
func DefinitionRoots(projectPath, cwd, home string) []DefinitionRoot {
	var roots []DefinitionRoot

	if projectPath != "" {
		roots = append(roots, DefinitionRoot{
			Path:   filepath.Join(projectPath, ".agentflow", "workflows"),
			Source: "project",
		})
	}

	if cwd != "" {
		roots = append(roots, DefinitionRoot{
			Path:   filepath.Join(cwd, ".agentflow", "workflows"),
			Source: "local",
		})
	}

	if home != "" {
		roots = append(roots, DefinitionRoot{
			Path:   filepath.Join(home, ".agentflow", "workflows"),
			Source: "global",
		})
	}

	if cwd != "" {
		localSamples := filepath.Join(cwd, "samples", "workflows")
		if _, err := os.Stat(localSamples); err == nil {
			roots = append(roots, DefinitionRoot{
				Path:   localSamples,
				Source: "samples",
			})
		}
	}

	return roots
}

// ProjectDefinitionRoots returns workflow definition roots scoped to a single
// project path, including the project's .agentflow/workflows and
// projectPath/samples/workflows directories.
func ProjectDefinitionRoots(projectPath string) []DefinitionRoot {
	var roots []DefinitionRoot
	roots = append(roots, DefinitionRoot{
		Path:   filepath.Join(projectPath, ".agentflow", "workflows"),
		Source: "project",
	})
	projectSamples := filepath.Join(projectPath, "samples", "workflows")
	if _, err := os.Stat(projectSamples); err == nil {
		roots = append(roots, DefinitionRoot{
			Path:   projectSamples,
			Source: "samples",
		})
	}
	return roots
}
