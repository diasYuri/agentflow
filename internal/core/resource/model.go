package resource

import (
	"fmt"
	"strings"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Kind string

const (
	KindWorkspace          Kind = "workspace"
	KindProject            Kind = "project"
	KindRepository         Kind = "repository"
	KindWorkflowDefinition Kind = "workflow_definition"
	KindRun                Kind = "run"
	KindSession            Kind = "session"
	KindArtifact           Kind = "artifact"
	KindConfiguration      Kind = "configuration"
	KindPolicy             Kind = "policy"
)

type Scope string

const (
	ScopeWorkspace Scope = "workspace"
	ScopeProject   Scope = "project"
)

type Owner struct {
	WorkspaceID coreworkspace.WorkspaceID `json:"workspace_id"`
	ProjectID   coreworkspace.ProjectID   `json:"project_id,omitempty"`
}

type Resource struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Name  string `json:"name,omitempty"`
	Owner Owner  `json:"owner"`
}

func (o Owner) Scope() Scope {
	if strings.TrimSpace(string(o.ProjectID)) != "" {
		return ScopeProject
	}
	return ScopeWorkspace
}

func (o Owner) Context() coreworkspace.Context {
	return coreworkspace.Context{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID}.Normalize()
}

func (o Owner) Validate() error {
	if strings.TrimSpace(string(o.WorkspaceID)) == "" {
		return fmt.Errorf("resource workspace id is required")
	}
	if err := o.Context().Validate(); err != nil {
		return fmt.Errorf("invalid resource owner: %w", err)
	}
	return nil
}

func (r Resource) Validate() error {
	r.ID = strings.TrimSpace(r.ID)
	r.Name = strings.TrimSpace(r.Name)
	if r.ID == "" {
		return fmt.Errorf("resource id is required")
	}
	if strings.ContainsAny(r.Name, `/\\`) {
		return fmt.Errorf("resource name %q cannot contain path separators", r.Name)
	}
	if !r.Kind.IsKnown() {
		return fmt.Errorf("resource kind %q is not supported", r.Kind)
	}
	if err := r.Owner.Validate(); err != nil {
		return err
	}
	if !r.Kind.Allows(r.Owner.Scope()) {
		return fmt.Errorf("resource kind %q cannot be %s-scoped", r.Kind, r.Owner.Scope())
	}
	return nil
}

func (k Kind) IsKnown() bool {
	return k.Allows(ScopeWorkspace) || k.Allows(ScopeProject)
}

func (k Kind) Allows(scope Scope) bool {
	switch k {
	case KindWorkspace, KindProject:
		return scope == ScopeWorkspace
	case KindRepository:
		return scope == ScopeProject
	case KindWorkflowDefinition, KindRun, KindSession, KindArtifact, KindConfiguration, KindPolicy:
		return scope == ScopeWorkspace || scope == ScopeProject
	default:
		return false
	}
}
