package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func scope(value coreworkspace.Context) coreworkspace.Context { return value.Normalize() }

func marshal(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func unmarshal(data string, target any) error { return json.Unmarshal([]byte(data), target) }

func (s *Store) objective(ctx context.Context, scope coreworkspace.Context, id string) (coremaestro.Objective, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM maestro_objectives WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, scope.WorkspaceID, scope.ProjectID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coremaestro.Objective{}, coremaestro.ErrNotFound
	}
	if err != nil {
		return coremaestro.Objective{}, err
	}
	var value coremaestro.Objective
	if err := unmarshal(raw, &value); err != nil {
		return coremaestro.Objective{}, err
	}
	return value, nil
}

func writeEvents(ctx context.Context, tx *sql.Tx, events []coremaestro.EventEnvelope) error {
	nextSequence := map[string]int64{}
	for _, event := range events {
		event.Scope = scope(event.Scope)
		if err := event.Validate(); err != nil {
			return err
		}
		key := event.AggregateType + "\x00" + event.AggregateID
		sequence, ok := nextSequence[key]
		if !ok {
			var max sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT MAX(aggregate_sequence) FROM maestro_events WHERE aggregate_type = ? AND aggregate_id = ?`, event.AggregateType, event.AggregateID).Scan(&max); err != nil {
				return err
			}
			sequence = max.Int64
		}
		event.Sequence = sequence + 1
		nextSequence[key] = event.Sequence
		raw, err := marshal(event)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO maestro_events (id, workspace_id, project_id, aggregate_type, aggregate_id, aggregate_sequence, value_json) VALUES (?, ?, ?, ?, ?, ?, ?)`, event.ID, event.Scope.WorkspaceID, event.Scope.ProjectID, event.AggregateType, event.AggregateID, event.Sequence, raw)
		if err != nil {
			return err
		}
		cursor, err := result.LastInsertId()
		if err != nil {
			return err
		}
		event.Cursor = strconv.FormatInt(cursor, 10)
		raw, err = marshal(event)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE maestro_events SET value_json = ? WHERE cursor = ?`, raw, cursor); err != nil {
			return err
		}
	}
	return nil
}

func updateObjective(ctx context.Context, tx *sql.Tx, value coremaestro.Objective, expectedVersion int64) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE maestro_objectives SET version = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND version = ?`, value.Version, raw, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, expectedVersion)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM maestro_objectives WHERE id = ? AND workspace_id = ? AND project_id = ?`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return coremaestro.ErrNotFound
		}
		if err != nil {
			return err
		}
		return coremaestro.ErrVersionConflict
	}
	return nil
}

func eventCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid maestro event cursor %q", cursor)
	}
	return value, nil
}
