package sqlite

import (
	"context"
	"fmt"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
)

func (s *Store) SaveAssignment(ctx context.Context, value coremaestro.AgentAssignment, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.saveRecord(ctx, "maestro_assignments", value.ID, string(value.Scope.WorkspaceID), string(value.Scope.ProjectID), value, events)
}

func (s *Store) SaveDecision(ctx context.Context, value coremaestro.Decision, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.saveRecord(ctx, "maestro_decisions", value.ID, string(value.Scope.WorkspaceID), string(value.Scope.ProjectID), value, events)
}

func (s *Store) SaveEngineeringChange(ctx context.Context, value coremaestro.EngineeringChange, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.saveRecord(ctx, "maestro_engineering_changes", value.ID, string(value.Scope.WorkspaceID), string(value.Scope.ProjectID), value, events)
}

func (s *Store) SaveEvaluation(ctx context.Context, objective coremaestro.Objective, expectedObjectiveVersion int64, value coremaestro.Evaluation, events []coremaestro.EventEnvelope) error {
	objective.Scope = scope(objective.Scope)
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := updateObjective(ctx, tx, objective, expectedObjectiveVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_evaluations (id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) saveRecord(ctx context.Context, table, id, workspaceID, projectID string, value any, events []coremaestro.EventEnvelope) error {
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := fmt.Sprintf("INSERT INTO %s (id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?)", table)
	if _, err := tx.ExecContext(ctx, query, id, workspaceID, projectID, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}
