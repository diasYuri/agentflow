package maestro

import (
	"fmt"
	"strings"
)

type ActorKind string

const (
	ActorUser    ActorKind = "user"
	ActorService ActorKind = "service"
	ActorChannel ActorKind = "channel"
)

type Actor struct {
	ID          string    `json:"id"`
	Kind        ActorKind `json:"kind"`
	DisplayName string    `json:"display_name,omitempty"`
}

func (a Actor) Validate() error {
	if strings.TrimSpace(a.ID) == "" {
		return fmt.Errorf("actor id is required")
	}
	if a.Kind != ActorUser && a.Kind != ActorService && a.Kind != ActorChannel {
		return fmt.Errorf("unsupported actor kind %q", a.Kind)
	}
	return nil
}

type PolicyContext struct {
	PolicyID    string         `json:"policy_id,omitempty"`
	Version     string         `json:"version,omitempty"`
	Constraints map[string]any `json:"constraints,omitempty"`
}

type PolicyDecision struct {
	Rule             string `json:"rule,omitempty"`
	Summary          string `json:"summary,omitempty"`
	ApprovalRequired bool   `json:"approval_required"`
}
