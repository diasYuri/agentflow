package chatagent

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/diasYuri/agentflow/internal/workflowctl/definitions"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

type listWorkflowsOutput struct {
	Definitions []definitions.Summary `json:"definitions"`
}

func listProjectWorkflows(ctx context.Context, projectPath string) ([]definitions.Summary, error) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil, nil
	}
	return definitions.List(ctx, paths.ProjectDefinitionRoots(projectPath))
}

func listDaemonWorkflows(ctx context.Context, env *ToolEnvironment) ([]definitions.Summary, error) {
	if env.Definitions == nil {
		return nil, nil
	}
	resp, err := env.Definitions.ListWorkflowDefinitions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list workflow definitions: %w", err)
	}
	out := make([]definitions.Summary, 0, len(resp.Definitions))
	for _, def := range resp.Definitions {
		out = append(out, definitions.Summary{
			Name:        def.Name,
			Version:     def.Version,
			Description: def.Description,
			Path:        def.ID,
			Source:      "daemon",
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}
