package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) CreateHarnessSession(ctx context.Context, value coremaestro.HarnessSession, events []coremaestro.EventEnvelope) error {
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_harness_sessions (id, workspace_id, project_id, version, value_json) VALUES (?, ?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.Version, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetHarnessSession(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.HarnessSession, error) {
	valueScope = scope(valueScope)
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM maestro_harness_sessions WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coremaestro.HarnessSession{}, coremaestro.ErrNotFound
	}
	if err != nil {
		return coremaestro.HarnessSession{}, err
	}
	var value coremaestro.HarnessSession
	if err := unmarshal(raw, &value); err != nil {
		return coremaestro.HarnessSession{}, err
	}
	return value, nil
}

func (s *Store) UpdateHarnessSession(ctx context.Context, value coremaestro.HarnessSession, expectedVersion int64, events []coremaestro.EventEnvelope) error {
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
	if err := updateHarnessSession(ctx, tx, value, expectedVersion, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateHarnessTurn(ctx context.Context, value coremaestro.HarnessTurn, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshalHarnessTurn(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO maestro_harness_turns (id, session_id, workspace_id, project_id, version, value_json) VALUES (?, ?, ?, ?, ?, ?)`, value.ID, value.SessionID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.Version, raw); err != nil {
		return err
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateHarnessTurn(ctx context.Context, value coremaestro.HarnessTurn, expectedVersion int64, events []coremaestro.EventEnvelope) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshalHarnessTurn(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE maestro_harness_turns SET version = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND version = ?`, value.Version, raw, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, expectedVersion)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return harnessRecordUpdateError(ctx, tx, "maestro_harness_turns", value.ID, value.Scope, coremaestro.ErrNotFound)
	}
	if err := writeEvents(ctx, tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListHarnessTurns(ctx context.Context, valueScope coreworkspace.Context, sessionID string) ([]coremaestro.HarnessTurn, error) {
	valueScope = scope(valueScope)
	rows, err := s.db.QueryContext(ctx, `SELECT value_json FROM maestro_harness_turns WHERE workspace_id = ? AND project_id = ? AND session_id = ? ORDER BY id`, valueScope.WorkspaceID, valueScope.ProjectID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []coremaestro.HarnessTurn
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.HarnessTurn
		if err := unmarshalHarnessTurn(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

type storedHarnessTurn struct {
	Turn   coremaestro.HarnessTurn `json:"turn"`
	Input  string                  `json:"input,omitempty"`
	Output string                  `json:"output,omitempty"`
}

func marshalHarnessTurn(value coremaestro.HarnessTurn) (string, error) {
	return marshal(storedHarnessTurn{Turn: value, Input: value.Input, Output: value.Output})
}

func unmarshalHarnessTurn(raw string, target *coremaestro.HarnessTurn) error {
	var stored storedHarnessTurn
	if err := unmarshal(raw, &stored); err != nil {
		return err
	}
	*target = stored.Turn
	target.Input, target.Output = stored.Input, stored.Output
	return nil
}

func updateHarnessSession(ctx context.Context, tx *sql.Tx, value coremaestro.HarnessSession, expectedVersion int64, raw string) error {
	result, err := tx.ExecContext(ctx, `UPDATE maestro_harness_sessions SET version = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND version = ?`, value.Version, raw, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, expectedVersion)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return harnessRecordUpdateError(ctx, tx, "maestro_harness_sessions", value.ID, value.Scope, coremaestro.ErrNotFound)
	}
	return nil
}

func harnessRecordUpdateError(ctx context.Context, tx *sql.Tx, table, id string, valueScope coreworkspace.Context, notFound error) error {
	var exists int
	query := fmt.Sprintf("SELECT 1 FROM %s WHERE id = ? AND workspace_id = ? AND project_id = ?", table)
	err := tx.QueryRowContext(ctx, query, id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound
	}
	if err != nil {
		return err
	}
	return coremaestro.ErrVersionConflict
}
