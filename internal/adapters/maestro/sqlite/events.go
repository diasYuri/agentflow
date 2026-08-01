package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) ReadEvents(ctx context.Context, valueScope coreworkspace.Context, cursor string, limit int) ([]coremaestro.EventEnvelope, string, error) {
	valueScope = scope(valueScope)
	after, err := eventCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cursor, value_json FROM maestro_events WHERE workspace_id = ? AND project_id = ? AND cursor > ? ORDER BY cursor LIMIT ?`, valueScope.WorkspaceID, valueScope.ProjectID, after, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	values := make([]coremaestro.EventEnvelope, 0, limit)
	for rows.Next() {
		value, err := scanEvent(rows)
		if err != nil {
			return nil, "", err
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(values) > limit {
		next = values[limit-1].Cursor
		values = values[:limit]
	}
	return values, next, nil
}

func (s *Store) ReadOutbox(ctx context.Context, consumer string, limit int) ([]coremaestro.EventEnvelope, error) {
	if consumer == "" {
		return nil, fmt.Errorf("outbox consumer is required")
	}
	if limit <= 0 {
		limit = 50
	}
	var after int64
	err := s.db.QueryRowContext(ctx, `SELECT cursor FROM maestro_outbox_consumers WHERE consumer = ?`, consumer).Scan(&after)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cursor, value_json FROM maestro_events WHERE cursor > ? ORDER BY cursor LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.EventEnvelope{}
	for rows.Next() {
		value, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) AcknowledgeOutbox(ctx context.Context, consumer, cursor string) error {
	if consumer == "" {
		return fmt.Errorf("outbox consumer is required")
	}
	value, err := eventCursor(cursor)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_outbox_consumers (consumer, cursor) VALUES (?, ?) ON CONFLICT(consumer) DO UPDATE SET cursor = MAX(cursor, excluded.cursor)`, consumer, value)
	return err
}

type eventRow interface{ Scan(...any) error }

func scanEvent(row eventRow) (coremaestro.EventEnvelope, error) {
	var cursor int64
	var raw string
	if err := row.Scan(&cursor, &raw); err != nil {
		return coremaestro.EventEnvelope{}, err
	}
	var value coremaestro.EventEnvelope
	if err := unmarshal(raw, &value); err != nil {
		return coremaestro.EventEnvelope{}, err
	}
	value.Cursor = strconv.FormatInt(cursor, 10)
	return value, nil
}
