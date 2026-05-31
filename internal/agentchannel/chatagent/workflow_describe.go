package chatagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/workflowctl/definitions"
)

func describeLocalWorkflowDefinition(ctx context.Context, env *ToolEnvironment, ref string) (describeWorkflowOutput, bool, error) {
	if env == nil {
		return describeWorkflowOutput{}, false, nil
	}
	projectPath := strings.TrimSpace(env.ProjectPath)
	if projectPath == "" {
		return describeWorkflowOutput{}, false, nil
	}

	roots := []string{
		filepath.Join(projectPath, ".agentflow", "workflows"),
		filepath.Join(projectPath, "samples", "workflows"),
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		roots = append(roots, filepath.Join(home, ".agentflow", "workflows"))
	}

	detail, ok, err := definitions.Describe(ctx, ref, roots)
	if err != nil {
		return describeWorkflowOutput{}, false, err
	}
	if !ok {
		return describeWorkflowOutput{}, false, nil
	}

	return describeWorkflowOutput{
		Definition: daemon.WorkflowDefinition{
			ID:          detail.Path,
			Name:        detail.Name,
			Version:     detail.Version,
			Description: detail.Description,
			Inputs:      detail.Inputs,
			Outputs:     detail.Outputs,
			Graph:       detail.Graph,
			Order:       detail.Order,
			Spec:        detail.Spec,
		},
		RequiredInputs: definitions.RequiredInputs(detail.Inputs),
	}, true, nil
}

func loadWorkflowDefinitionForTool(ctx context.Context, env *ToolEnvironment, ref string) (daemon.WorkflowDefinition, bool, error) {
	if detail, ok, err := describeLocalWorkflowDefinition(ctx, env, ref); err != nil {
		return daemon.WorkflowDefinition{}, false, err
	} else if ok {
		return detail.Definition, true, nil
	}

	if env == nil || env.Definitions == nil {
		return daemon.WorkflowDefinition{}, false, nil
	}

	resp, err := env.Definitions.WorkflowDefinition(ctx, ref)
	if err != nil {
		return daemon.WorkflowDefinition{}, false, fmt.Errorf("load workflow definition %s: %w", ref, err)
	}
	return resp.WorkflowDefinition, true, nil
}
