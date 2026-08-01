package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

func (s *WorkflowDefinitionService) definitionPath(id string) string {
	return filepath.Join(s.rootDir, id+".json")
}

func (s *WorkflowDefinitionService) definitionPathFor(def WorkflowDefinition) string {
	root := s.rootDir
	workspaceID := normalizeDefinitionWorkspace(def.WorkspaceID)
	projectID := normalizeDefinitionProject(def.ProjectID)
	if workspaceID != "default" {
		root = filepath.Join(filepath.Dir(filepath.Dir(s.rootDir)), "workspaces", workspaceID, "workflows", "internal")
	}
	if projectID != "" {
		base := filepath.Dir(filepath.Dir(s.rootDir))
		if workspaceID == "default" {
			root = filepath.Join(base, "projects", projectID, "workflows", "internal")
		} else {
			root = filepath.Join(base, "workspaces", workspaceID, "projects", projectID, "workflows", "internal")
		}
	}
	return filepath.Join(root, def.ID+".json")
}

func (s *WorkflowDefinitionService) ensureMirror(def WorkflowDefinition) error {
	if s == nil {
		return fmt.Errorf("workflow definition service is not configured")
	}
	specJSON, err := json.MarshalIndent(def.Spec, "", "  ")
	if err != nil {
		return err
	}
	return s.ensureMirrorPath(s.definitionPathFor(def), specJSON)
}

func (s *WorkflowDefinitionService) writeMirrorForRecord(record WorkflowDefinitionRecord) error {
	var spec workflow.WorkflowSpec
	if err := json.Unmarshal([]byte(record.SpecJSON), &spec); err != nil {
		return err
	}
	return s.ensureMirror(WorkflowDefinition{ID: record.ID, WorkspaceID: record.WorkspaceID, ProjectID: record.ProjectID, Spec: spec})
}

func (s *WorkflowDefinitionService) ensureMirrorBytes(id string, data []byte) error {
	return s.ensureMirrorPath(s.definitionPath(id), data)
}

func (s *WorkflowDefinitionService) ensureMirrorPath(path string, data []byte) error {
	if existing, err := os.ReadFile(path); err == nil {
		if bytes.Equal(existing, append(append([]byte(nil), data...), '\n')) {
			return nil
		}
	}
	return writeJSONAtomicBytes(path, data)
}

func (s *WorkflowDefinitionService) repository() ports.WorkflowRepository {
	return s
}

func workflowDefinitionFromSpec(id string, name string, spec workflow.WorkflowSpec, createdAt time.Time, updatedAt time.Time) (WorkflowDefinition, error) {
	plan, err := workflow.BuildPlan(spec)
	if err != nil {
		return WorkflowDefinition{}, fmt.Errorf("build workflow definition graph %q: %w", id, err)
	}
	var graph bytes.Buffer
	if err := workflow.WriteMermaidGraph(&graph, plan); err != nil {
		return WorkflowDefinition{}, fmt.Errorf("render workflow definition graph %q: %w", id, err)
	}
	inputs := spec.Inputs
	if inputs == nil {
		inputs = map[string]workflow.InputSpec{}
	}
	outputs := spec.Outputs
	if outputs == nil {
		outputs = map[string]workflow.OutputSpec{}
	}
	return WorkflowDefinition{
		ID:          id,
		Name:        name,
		Version:     spec.Version,
		Description: spec.Description,
		Inputs:      inputs,
		Outputs:     outputs,
		Graph:       graph.String(),
		Order:       append([]string(nil), plan.Order...),
		Spec:        spec,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}, nil
}

func prepareWorkflowDefinitionSpec(spec workflow.WorkflowSpec) (workflow.WorkflowSpec, []byte, error) {
	prepared := spec
	workflow.ApplyWorktreeDefaults(&prepared)
	if err := workflow.Validate(&prepared, nil, nil); err != nil {
		return workflow.WorkflowSpec{}, nil, err
	}
	data, err := json.MarshalIndent(prepared, "", "  ")
	if err != nil {
		return workflow.WorkflowSpec{}, nil, err
	}
	return prepared, data, nil
}

type compositeWorkflowRepository struct {
	internal ports.WorkflowRepository
	external ports.WorkflowRepository
}

func newCompositeWorkflowRepository(internal ports.WorkflowRepository, external ports.WorkflowRepository) ports.WorkflowRepository {
	if internal == nil {
		return external
	}
	if external == nil {
		return internal
	}
	return compositeWorkflowRepository{internal: internal, external: external}
}

func (r compositeWorkflowRepository) Load(ctx context.Context, ref string) (*workflow.WorkflowSpec, string, error) {
	if isWorkflowPathRef(ref) {
		return r.external.Load(ctx, ref)
	}
	if r.internal != nil {
		if spec, sourcePath, err := r.internal.Load(ctx, ref); err == nil {
			return spec, sourcePath, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}
	return r.external.Load(ctx, ref)
}

func isWorkflowPathRef(ref string) bool {
	return paths.IsWorkflowPath(ref)
}

func defaultWorkflowDefinitionRoot() string {
	return filepath.Join(defaultAgentFlowRoot(), "workflows", "internal")
}

func writeJSONAtomicBytes(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".atomic-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
