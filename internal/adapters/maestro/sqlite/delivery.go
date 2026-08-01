package sqlite

import (
	"context"
	"database/sql"
	"errors"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) GetAssignment(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.AgentAssignment, error) {
	var value coremaestro.AgentAssignment
	if err := s.getRecord(ctx, "maestro_assignments", scope(valueScope), id, &value); err != nil {
		return coremaestro.AgentAssignment{}, err
	}
	return value, nil
}

func (s *Store) UpdateAssignment(ctx context.Context, value coremaestro.AgentAssignment, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.updateJSONVersionedRecord(ctx, "maestro_assignments", value.ID, value.Scope, value, expectedVersion, events)
}

func (s *Store) GetEngineeringChange(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.EngineeringChange, error) {
	var value coremaestro.EngineeringChange
	if err := s.getRecord(ctx, "maestro_engineering_changes", scope(valueScope), id, &value); err != nil {
		return coremaestro.EngineeringChange{}, err
	}
	return value, nil
}

func (s *Store) UpdateEngineeringChange(ctx context.Context, value coremaestro.EngineeringChange, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.updateJSONVersionedRecord(ctx, "maestro_engineering_changes", value.ID, value.Scope, value, expectedVersion, events)
}

func (s *Store) SaveVerificationReport(ctx context.Context, value coremaestro.VerificationReport, events []coremaestro.EventEnvelope) error {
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_verification_reports (id, change_id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?, ?)`, value.ID, value.ChangeID, value.Scope.WorkspaceID, value.Scope.ProjectID, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListVerificationReports(ctx context.Context, valueScope coreworkspace.Context, changeID string) ([]coremaestro.VerificationReport, error) {
	valueScope = scope(valueScope)
	rows, err := s.db.QueryContext(ctx, `SELECT value_json FROM maestro_verification_reports WHERE workspace_id = ? AND project_id = ? AND change_id = ? ORDER BY id`, valueScope.WorkspaceID, valueScope.ProjectID, changeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.VerificationReport{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.VerificationReport
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) SaveEngineeringDelivery(ctx context.Context, value coremaestro.EngineeringDelivery, events []coremaestro.EventEnvelope) error {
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_engineering_deliveries (id, change_id, workspace_id, project_id, version, value_json) VALUES (?, ?, ?, ?, ?, ?)`, value.ID, value.ChangeID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.Version, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetEngineeringDelivery(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.EngineeringDelivery, error) {
	valueScope = scope(valueScope)
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM maestro_engineering_deliveries WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coremaestro.EngineeringDelivery{}, coremaestro.ErrNotFound
	}
	if err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	var value coremaestro.EngineeringDelivery
	if err := unmarshal(raw, &value); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	return value, nil
}

func (s *Store) UpdateEngineeringDelivery(ctx context.Context, value coremaestro.EngineeringDelivery, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.updateVersionedRecord(ctx, "maestro_engineering_deliveries", value.ID, value.Scope, value, expectedVersion, events)
}

func (s *Store) getRecord(ctx context.Context, table string, valueScope coreworkspace.Context, id string, destination any) error {
	var raw string
	query := `SELECT value_json FROM ` + table + ` WHERE id = ? AND workspace_id = ? AND project_id = ?`
	err := s.db.QueryRowContext(ctx, query, id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coremaestro.ErrNotFound
	}
	if err != nil {
		return err
	}
	return unmarshal(raw, destination)
}

func (s *Store) updateVersionedRecord(ctx context.Context, table, id string, valueScope coreworkspace.Context, value any, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `UPDATE ` + table + ` SET version = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND version = ?`
	result, err := tx.ExecContext(ctx, query, expectedVersion+1, raw, id, valueScope.WorkspaceID, valueScope.ProjectID, expectedVersion)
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

func (s *Store) updateJSONVersionedRecord(ctx context.Context, table, id string, valueScope coreworkspace.Context, value any, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `UPDATE ` + table + ` SET value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND json_extract(value_json, '$.version') = ?`
	result, err := tx.ExecContext(ctx, query, raw, id, valueScope.WorkspaceID, valueScope.ProjectID, expectedVersion)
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
