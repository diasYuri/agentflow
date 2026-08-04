package channel

import (
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type IdentityMapping struct {
	ID                  string                    `json:"id"`
	Channel             string                    `json:"channel"`
	ExternalWorkspaceID string                    `json:"external_workspace_id"`
	ExternalUserID      string                    `json:"external_user_id"`
	Actor               maestro.Actor             `json:"actor"`
	WorkspaceID         coreworkspace.WorkspaceID `json:"workspace_id"`
	ProjectIDs          []coreworkspace.ProjectID `json:"project_ids,omitempty"`
	Actions             []string                  `json:"actions"`
	CreatedAt           time.Time                 `json:"created_at"`
	RevokedAt           time.Time                 `json:"revoked_at,omitempty"`
}

func (m IdentityMapping) Validate() error {
	m.ID = strings.TrimSpace(m.ID)
	m.Channel = strings.TrimSpace(m.Channel)
	m.ExternalWorkspaceID = strings.TrimSpace(m.ExternalWorkspaceID)
	m.ExternalUserID = strings.TrimSpace(m.ExternalUserID)
	if m.ID == "" || m.Channel == "" || m.ExternalWorkspaceID == "" || m.ExternalUserID == "" {
		return fmt.Errorf("mapping id, channel, external workspace, and external user are required")
	}
	if err := m.Actor.Validate(); err != nil {
		return err
	}
	if err := (coreworkspace.Context{WorkspaceID: m.WorkspaceID}).Validate(); err != nil {
		return err
	}
	if len(m.Actions) == 0 {
		return fmt.Errorf("mapping actions are required")
	}
	for _, action := range m.Actions {
		if strings.TrimSpace(action) == "" {
			return fmt.Errorf("mapping action is required")
		}
	}
	return nil
}

func (m IdentityMapping) Allows(scope coreworkspace.Context, action string) bool {
	scope = scope.Normalize()
	if m.RevokedAt.IsZero() == false || m.WorkspaceID != scope.WorkspaceID {
		return false
	}
	foundAction := false
	for _, candidate := range m.Actions {
		if candidate == action {
			foundAction = true
			break
		}
	}
	if !foundAction {
		return false
	}
	if scope.ProjectID == "" || len(m.ProjectIDs) == 0 {
		return true
	}
	for _, projectID := range m.ProjectIDs {
		if projectID == scope.ProjectID {
			return true
		}
	}
	return false
}
