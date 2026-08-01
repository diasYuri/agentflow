package maestro

import (
	"fmt"
	"strings"
	"time"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const EventSchemaVersion = 1

type EventEnvelope struct {
	ID            string                `json:"id"`
	SchemaVersion int                   `json:"schema_version"`
	Cursor        string                `json:"cursor,omitempty"`
	AggregateType string                `json:"aggregate_type"`
	AggregateID   string                `json:"aggregate_id"`
	Sequence      int64                 `json:"sequence,omitempty"`
	Type          string                `json:"type"`
	Scope         coreworkspace.Context `json:"scope"`
	Actor         Actor                 `json:"actor"`
	ObjectiveID   string                `json:"objective_id,omitempty"`
	PlanID        string                `json:"plan_id,omitempty"`
	TaskID        string                `json:"task_id,omitempty"`
	DecisionID    string                `json:"decision_id,omitempty"`
	Provider      string                `json:"provider,omitempty"`
	Model         string                `json:"model,omitempty"`
	Cost          *float64              `json:"cost,omitempty"`
	Duration      time.Duration         `json:"duration,omitempty"`
	Version       int64                 `json:"version"`
	CorrelationID string                `json:"correlation_id"`
	CausationID   string                `json:"causation_id,omitempty"`
	OccurredAt    time.Time             `json:"occurred_at"`
	Data          map[string]any        `json:"data,omitempty"`
}

func (e EventEnvelope) Validate() error {
	if strings.TrimSpace(e.ID) == "" || strings.TrimSpace(e.AggregateType) == "" || strings.TrimSpace(e.AggregateID) == "" || strings.TrimSpace(e.Type) == "" {
		return fmt.Errorf("event id, aggregate type, aggregate id, and type are required")
	}
	if e.SchemaVersion != EventSchemaVersion {
		return fmt.Errorf("unsupported event schema version %d", e.SchemaVersion)
	}
	if err := e.Scope.Normalize().Validate(); err != nil {
		return fmt.Errorf("invalid event scope: %w", err)
	}
	if err := e.Actor.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(e.CorrelationID) == "" {
		return fmt.Errorf("event correlation id is required")
	}
	if e.Version <= 0 {
		return fmt.Errorf("event aggregate version must be positive")
	}
	if e.Sequence < 0 {
		return fmt.Errorf("event sequence cannot be negative")
	}
	return nil
}
