package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) SaveTrace(ctx context.Context, value coremaestro.Trace) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_traces (id, workspace_id, project_id, task_class, provider, model, occurred_at, value_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.TaskClass, value.Provider, value.Model, value.OccurredAt.UTC().Format(time.RFC3339Nano), raw)
	return err
}

func (s *Store) ListTraces(ctx context.Context, valueScope coreworkspace.Context, from, until time.Time) ([]coremaestro.Trace, error) {
	valueScope = scope(valueScope)
	query := `SELECT value_json FROM maestro_traces WHERE workspace_id = ? AND project_id = ?`
	args := []any{valueScope.WorkspaceID, valueScope.ProjectID}
	if !from.IsZero() {
		query += ` AND occurred_at >= ?`
		args = append(args, from.UTC().Format(time.RFC3339Nano))
	}
	if !until.IsZero() {
		query += ` AND occurred_at < ?`
		args = append(args, until.UTC().Format(time.RFC3339Nano))
	}
	query += ` ORDER BY occurred_at, id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.Trace{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.Trace
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) SaveScorecard(ctx context.Context, value coremaestro.Scorecard) error {
	value.Scope = scope(value.Scope)
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_scorecards (workspace_id, project_id, task_class, provider, model, value_json) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(workspace_id, project_id, task_class, provider, model) DO UPDATE SET value_json = excluded.value_json`, value.Scope.WorkspaceID, value.Scope.ProjectID, value.TaskClass, value.Provider, value.Model, raw)
	return err
}

func (s *Store) ListScorecards(ctx context.Context, valueScope coreworkspace.Context, taskClass string) ([]coremaestro.Scorecard, error) {
	valueScope = scope(valueScope)
	query := `SELECT value_json FROM maestro_scorecards WHERE workspace_id = ? AND project_id = ?`
	args := []any{valueScope.WorkspaceID, valueScope.ProjectID}
	if taskClass != "" {
		query += ` AND task_class = ?`
		args = append(args, taskClass)
	}
	query += ` ORDER BY task_class, provider, model`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.Scorecard{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.Scorecard
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) SaveRoutingDecision(ctx context.Context, value coremaestro.RoutingDecision) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_routing_decisions (id, workspace_id, project_id, task_class, created_at, value_json) VALUES (?, ?, ?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.TaskClass, value.CreatedAt.UTC().Format(time.RFC3339Nano), raw)
	return err
}

func (s *Store) SaveEvaluationRecord(ctx context.Context, value coremaestro.Evaluation) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_trace_evaluations (id, trace_id, workspace_id, project_id, created_at, value_json) VALUES (?, ?, ?, ?, ?, ?)`, value.ID, value.TraceID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.CreatedAt.UTC().Format(time.RFC3339Nano), raw)
	return err
}

func (s *Store) ListEvaluationRecords(ctx context.Context, valueScope coreworkspace.Context, traceID string) ([]coremaestro.Evaluation, error) {
	valueScope = scope(valueScope)
	query := `SELECT value_json FROM maestro_trace_evaluations WHERE workspace_id = ? AND project_id = ?`
	args := []any{valueScope.WorkspaceID, valueScope.ProjectID}
	if traceID != "" {
		query += ` AND trace_id = ?`
		args = append(args, traceID)
	}
	query += ` ORDER BY created_at, id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.Evaluation{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.Evaluation
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) ListRoutingDecisions(ctx context.Context, valueScope coreworkspace.Context, taskClass string, limit int) ([]coremaestro.RoutingDecision, error) {
	if limit <= 0 {
		limit = 50
	}
	valueScope = scope(valueScope)
	query := `SELECT value_json FROM maestro_routing_decisions WHERE workspace_id = ? AND project_id = ?`
	args := []any{valueScope.WorkspaceID, valueScope.ProjectID}
	if taskClass != "" {
		query += ` AND task_class = ?`
		args = append(args, taskClass)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coremaestro.RoutingDecision{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value coremaestro.RoutingDecision
		if err := unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) PurgeTracesBefore(ctx context.Context, before time.Time) error {
	if before.IsZero() {
		return fmt.Errorf("trace retention cutoff is required")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM maestro_traces WHERE occurred_at < ?`, before.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) SaveEvaluationDataset(ctx context.Context, value coremaestro.EvaluationDataset) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	return s.saveObservation(ctx, "maestro_evaluation_datasets", value.ID, value.Scope, value)
}

func (s *Store) GetEvaluationDataset(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.EvaluationDataset, error) {
	var value coremaestro.EvaluationDataset
	err := s.getObservation(ctx, "maestro_evaluation_datasets", scope(valueScope), id, &value)
	return value, err
}

func (s *Store) SaveReplay(ctx context.Context, value coremaestro.Replay) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_replays (id, dataset_id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?, ?)`, value.ID, value.DatasetID, value.Scope.WorkspaceID, value.Scope.ProjectID, raw)
	return err
}

func (s *Store) GetReplay(ctx context.Context, valueScope coreworkspace.Context, id string) (coremaestro.Replay, error) {
	var value coremaestro.Replay
	err := s.getObservation(ctx, "maestro_replays", scope(valueScope), id, &value)
	return value, err
}

func (s *Store) SaveHarnessChangeProposal(ctx context.Context, value coremaestro.HarnessChangeProposal) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO maestro_harness_change_proposals (id, workspace_id, project_id, version, value_json) VALUES (?, ?, ?, ?, ?)`, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, value.Version, raw)
	return err
}

func (s *Store) UpdateHarnessChangeProposal(ctx context.Context, value coremaestro.HarnessChangeProposal, expectedVersion int64) error {
	value.Scope = scope(value.Scope)
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE maestro_harness_change_proposals SET version = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND version = ?`, value.Version, raw, value.ID, value.Scope.WorkspaceID, value.Scope.ProjectID, expectedVersion)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return coremaestro.ErrVersionConflict
	}
	return nil
}

func (s *Store) saveObservation(ctx context.Context, table, id string, valueScope coreworkspace.Context, value any) error {
	raw, err := marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s (id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?)`, table), id, valueScope.WorkspaceID, valueScope.ProjectID, raw)
	return err
}

func (s *Store) getObservation(ctx context.Context, table string, valueScope coreworkspace.Context, id string, target any) error {
	var raw string
	err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT value_json FROM %s WHERE id = ? AND workspace_id = ? AND project_id = ?`, table), id, valueScope.WorkspaceID, valueScope.ProjectID).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return coremaestro.ErrNotFound
		}
		return err
	}
	return unmarshal(raw, target)
}
