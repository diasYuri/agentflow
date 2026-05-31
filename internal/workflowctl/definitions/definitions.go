// Package definitions provides shared workflow definition listing and describing.
// Used by both the CLI and the agent channel to avoid duplicating filesystem
// scanning, YAML decoding, and graph generation logic.
package definitions

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

// Summary holds metadata for a single workflow definition.
type Summary struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	NodeCount   int    `json:"node_count"`
	Path        string `json:"path"`
	Source      string `json:"source"`
}

// List scans the given roots for workflow definition files and returns a
// deduplicated, sorted list of summaries. Workflows are identified by name;
// the first occurrence wins.
func List(ctx context.Context, roots []paths.DefinitionRoot) ([]Summary, error) {
	seen := make(map[string]struct{})
	var definitions []Summary
	for _, root := range roots {
		entries, err := os.ReadDir(root.Path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read workflow definitions %s: %w", root.Path, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !paths.IsWorkflowDefinitionFile(entry.Name()) {
				continue
			}
			path := filepath.Join(root.Path, entry.Name())
			spec, err := yamlrepo.DecodeWorkflow(path)
			if err != nil {
				continue
			}
			if spec.Name == "" {
				continue
			}
			if _, ok := seen[spec.Name]; ok {
				continue
			}
			seen[spec.Name] = struct{}{}
			definitions = append(definitions, Summary{
				Name:        spec.Name,
				Version:     spec.Version,
				Description: spec.Description,
				NodeCount:   len(spec.Nodes),
				Path:        path,
				Source:      root.Source,
			})
		}
	}
	sort.SliceStable(definitions, func(i, j int) bool {
		return definitions[i].Name < definitions[j].Name
	})
	return definitions, nil
}

// Detail holds the full description of a workflow definition.
type Detail struct {
	Name        string
	Version     string
	Description string
	NodeCount   int
	Path        string
	Inputs      map[string]workflow.InputSpec
	Outputs     map[string]workflow.OutputSpec
	Graph       string
	Order       []string
	Nodes       map[string]workflow.PlannedNode
	Spec        workflow.WorkflowSpec
}

// RequiredInputs returns the names of inputs marked as required.
func RequiredInputs(inputs map[string]workflow.InputSpec) []string {
	if len(inputs) == 0 {
		return nil
	}
	required := make([]string, 0, len(inputs))
	for name, input := range inputs {
		if input.Required {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	return required
}

// Describe loads a workflow by reference from the given roots, builds its
// execution plan, and generates a mermaid graph. The bool return indicates
// whether the workflow was found. If the workflow cannot be found, a nil
// error is returned with the bool set to false.
func Describe(ctx context.Context, ref string, roots []string) (Detail, bool, error) {
	if strings.TrimSpace(ref) == "" {
		return Detail{}, false, nil
	}
	repo := yamlrepo.NewWorkflowRepository(roots...)
	spec, sourcePath, err := repo.Load(ctx, ref)
	if err != nil {
		if IsMissingWorkflowDefinitionError(err) {
			return Detail{}, false, nil
		}
		return Detail{}, false, fmt.Errorf("describe workflow %s: %w", ref, err)
	}
	plan, err := workflow.BuildPlan(*spec)
	if err != nil {
		return Detail{}, false, fmt.Errorf("describe workflow %s: %w", ref, err)
	}
	var graph bytes.Buffer
	if err := workflow.WriteMermaidGraph(&graph, plan); err != nil {
		return Detail{}, false, fmt.Errorf("describe workflow %s: %w", ref, err)
	}
	return Detail{
		Name:        spec.Name,
		Version:     spec.Version,
		Description: spec.Description,
		NodeCount:   len(spec.Nodes),
		Path:        sourcePath,
		Inputs:      spec.Inputs,
		Outputs:     spec.Outputs,
		Graph:       graph.String(),
		Order:       plan.Order,
		Nodes:       plan.Nodes,
		Spec:        *spec,
	}, true, nil
}

// IsMissingWorkflowDefinitionError reports whether err indicates that a
// workflow definition could not be found (as opposed to a decode or I/O error).
func IsMissingWorkflowDefinitionError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist") || os.IsNotExist(err)
}
