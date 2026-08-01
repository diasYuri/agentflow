package sqlite

import (
	"context"
	"database/sql"
	"errors"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) CreateObjective(ctx context.Context, value coremaestro.Objective, events []coremaestro.EventEnvelope) error {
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_objectives (id, workspace_id, project_id, version, value_json) VALUES (?, ?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.Version, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetObjective(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.Objective, error) {
	return s.objective(ctx, scope(valueScope), id)
}

func (s *Store) ListObjectives(ctx context.Context, valueScope coreworkspace.Context, cursor string, limit int) ([]coremaestro.Objective, string, error) {
	valueScope = scope(valueScope)
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT value_json FROM maestro_objectives WHERE workspace_id = ? AND project_id = ?`
	args := []any{valueScope.WorkspaceID, valueScope.ProjectID}
	if cursor != "" {
		query += ` AND id > ?`
		args = append(args, cursor)
	}
	query += ` ORDER BY id LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	values := make([]coremaestro.Objective, 0, limit)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, "", err
		}
		var value coremaestro.Objective
		if err := unmarshal(raw, &value); err != nil {
			return nil, "", err
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(values) > limit {
		next = values[limit-1].ID
		values = values[:limit]
	}
	return values, next, nil
}

func (s *Store) UpdateObjective(ctx context.Context, value coremaestro.Objective, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := updateObjective(ctx, tx, value, expectedVersion); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SavePlan(ctx context.Context, objective coremaestro.Objective, expectedObjectiveVersion int64, plan coremaestro.Plan, events []coremaestro.EventEnvelope) error {
	objective.Scope = scope(objective.Scope)
	plan.Scope = scope(plan.Scope)
	if err := plan.Validate(); err != nil {
		return err
	}
	raw, err := marshal(plan)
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_plans (id, objective_id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET objective_id = excluded.objective_id, workspace_id = excluded.workspace_id, project_id = excluded.project_id, value_json = excluded.value_json`, plan.ID, plan.ObjectiveID, plan.Scope.WorkspaceID, plan.Scope.ProjectID, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdatePlan(ctx context.Context, plan coremaestro.Plan, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	plan.Scope = scope(plan.Scope)
	if err := plan.Validate(); err != nil {
		return err
	}
	raw, err := marshal(plan)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE maestro_plans SET value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND json_extract(value_json, '$.version') = ?`, raw, plan.ID, plan.Scope.WorkspaceID, plan.Scope.ProjectID, expectedVersion)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return coremaestro.ErrVersionConflict
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetPlan(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.Plan, error) {
	valueScope = scope(valueScope)
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM maestro_plans WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coremaestro.Plan{}, coremaestro.ErrNotFound
	}
	if err != nil {
		return coremaestro.Plan{}, err
	}
	var value coremaestro.Plan
	if err := unmarshal(raw, &value); err != nil {
		return coremaestro.Plan{}, err
	}
	return value, nil
}

func (s *Store) ListPlans(ctx context.Context, valueScope coreworkspace.Context, objectiveID string) ([]coremaestro.Plan, error) {
	valueScope = scope(valueScope)
	rows, err := s.db.QueryContext(ctx, `SELECT value_json FROM maestro_plans WHERE workspace_id = ? AND project_id = ? AND objective_id = ? ORDER BY id`, valueScope.WorkspaceID, valueScope.ProjectID, objectiveID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.Plan{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.Plan
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
