package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	coreexecution "github.com/diasYuri/agentflow/internal/core/execution"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Store struct{ db *sql.DB }

func Open(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("sqlite path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
PRAGMA busy_timeout = 5000;
PRAGMA journal_mode = WAL;
CREATE TABLE IF NOT EXISTS executions (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '',
 target_kind TEXT NOT NULL, task_id TEXT NOT NULL DEFAULT '', run_id TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL, priority INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 paused_at TEXT, cancelled_at TEXT, version INTEGER NOT NULL, environment_json TEXT NOT NULL,
 checkpoint_json TEXT, lease_owner TEXT, lease_expires_at TEXT, fencing_token INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_executions_scope_created ON executions(workspace_id, project_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_executions_reconcile ON executions(status, lease_expires_at);
CREATE TABLE IF NOT EXISTS execution_attempts (
 id TEXT PRIMARY KEY, execution_id TEXT NOT NULL, number INTEGER NOT NULL, status TEXT NOT NULL,
 provider TEXT, runner TEXT NOT NULL, environment_json TEXT NOT NULL, worktree_ref TEXT, sandbox_ref TEXT,
 lease_token INTEGER NOT NULL, started_at TEXT NOT NULL, finished_at TEXT, outcome_json TEXT,
 UNIQUE(execution_id, number), FOREIGN KEY(execution_id) REFERENCES executions(id)
);
CREATE TABLE IF NOT EXISTS execution_outbox (
 id INTEGER PRIMARY KEY AUTOINCREMENT, execution_id TEXT NOT NULL, attempt_id TEXT, type TEXT NOT NULL,
 version INTEGER NOT NULL, occurred_at TEXT NOT NULL, data_json TEXT, published_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_execution_outbox_execution_id ON execution_outbox(execution_id, id);
CREATE TABLE IF NOT EXISTS execution_outbox_consumers (
 consumer TEXT PRIMARY KEY, last_event_id INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL
);
`)
	return err
}

func (s *Store) CreateExecution(ctx context.Context, value coreexecution.Execution) error {
	if err := value.Validate(); err != nil {
		return err
	}
	environment, err := json.Marshal(value.Environment)
	if err != nil {
		return err
	}
	var checkpoint any
	if value.Checkpoint != nil {
		checkpoint, err = json.Marshal(value.Checkpoint)
		if err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO executions (id, workspace_id, project_id, target_kind, task_id, run_id, status, priority, created_at, updated_at, paused_at, cancelled_at, version, environment_json, checkpoint_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.Workspace.WorkspaceID, value.Workspace.ProjectID, value.TargetKind, value.TaskID, value.RunID, value.Status, value.Priority, timestamp(value.CreatedAt), timestamp(value.UpdatedAt), nullableTimestamp(value.PausedAt), nullableTimestamp(value.CancelledAt), value.Version, environment, checkpoint)
	return err
}

func (s *Store) GetExecution(ctx context.Context, scope coreworkspace.Context, id string) (coreexecution.Execution, error) {
	scope = scope.Normalize()
	row := s.db.QueryRowContext(ctx, `SELECT id, workspace_id, project_id, target_kind, task_id, run_id, status, priority, created_at, updated_at, paused_at, cancelled_at, version, environment_json, checkpoint_json FROM executions WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, scope.WorkspaceID, scope.ProjectID)
	return scanExecution(row)
}

func (s *Store) ListExecutions(ctx context.Context, scope coreworkspace.Context, cursor string, limit int) ([]coreexecution.Execution, string, error) {
	scope = scope.Normalize()
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id, workspace_id, project_id, target_kind, task_id, run_id, status, priority, created_at, updated_at, paused_at, cancelled_at, version, environment_json, checkpoint_json FROM executions WHERE workspace_id = ? AND project_id = ?`
	args := []any{scope.WorkspaceID, scope.ProjectID}
	if cursor != "" {
		var created string
		if err := s.db.QueryRowContext(ctx, `SELECT created_at FROM executions WHERE id = ? AND workspace_id = ? AND project_id = ?`, cursor, scope.WorkspaceID, scope.ProjectID).Scan(&created); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return []coreexecution.Execution{}, "", nil
			}
			return nil, "", err
		}
		query += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, created, created, cursor)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	values := make([]coreexecution.Execution, 0, limit)
	for rows.Next() {
		value, err := scanExecution(rows)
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
		next = values[limit-1].ID
		values = values[:limit]
	}
	return values, next, nil
}

func (s *Store) ListAttempts(ctx context.Context, scope coreworkspace.Context, executionID string) ([]coreexecution.Attempt, error) {
	scope = scope.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.execution_id, a.number, a.status, a.provider, a.runner, a.environment_json, a.worktree_ref, a.sandbox_ref, a.lease_token, a.started_at, a.finished_at, a.outcome_json FROM execution_attempts a JOIN executions e ON e.id = a.execution_id WHERE a.execution_id = ? AND e.workspace_id = ? AND e.project_id = ? ORDER BY a.number`, executionID, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coreexecution.Attempt{}
	for rows.Next() {
		value, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) AcquireLease(ctx context.Context, executionID, owner string, ttl time.Duration, capacity coreexecution.Capacity, now time.Time) (coreexecution.Lease, error) {
	if ttl <= 0 {
		return coreexecution.Lease{}, fmt.Errorf("lease ttl must be positive")
	}
	if err := capacity.Validate(); err != nil {
		return coreexecution.Lease{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return coreexecution.Lease{}, err
	}
	defer tx.Rollback()
	var status coreexecution.Status
	var workspaceID, projectID string
	var currentOwner sql.NullString
	var expires sql.NullString
	var token int64
	err = tx.QueryRowContext(ctx, `SELECT status, workspace_id, project_id, lease_owner, lease_expires_at, fencing_token FROM executions WHERE id = ?`, executionID).Scan(&status, &workspaceID, &projectID, &currentOwner, &expires, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return coreexecution.Lease{}, coreexecution.ErrNotFound
	}
	if err != nil {
		return coreexecution.Lease{}, err
	}
	if status.Terminal() || status == coreexecution.StatusPaused {
		return coreexecution.Lease{}, coreexecution.ErrInvalidTransition
	}
	if currentOwner.Valid && expires.Valid {
		expiresAt, err := parseTimestamp(expires.String)
		if err != nil {
			return coreexecution.Lease{}, err
		}
		if expiresAt.After(now) {
			return coreexecution.Lease{}, coreexecution.ErrLeaseLost
		}
		if _, err := tx.ExecContext(ctx, `UPDATE execution_attempts SET status = ?, finished_at = ? WHERE execution_id = ? AND status = ? AND lease_token = ?`, coreexecution.AttemptLost, timestamp(now), executionID, coreexecution.AttemptRunning, token); err != nil {
			return coreexecution.Lease{}, err
		}
	}
	if capacity.Workspace > 0 {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM executions WHERE workspace_id = ? AND status = ? AND lease_expires_at > ?`, workspaceID, coreexecution.StatusRunning, timestamp(now)).Scan(&active); err != nil {
			return coreexecution.Lease{}, err
		}
		if active >= capacity.Workspace {
			return coreexecution.Lease{}, coreexecution.ErrCapacityExhausted
		}
	}
	if capacity.Project > 0 && projectID != "" {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM executions WHERE workspace_id = ? AND project_id = ? AND status = ? AND lease_expires_at > ?`, workspaceID, projectID, coreexecution.StatusRunning, timestamp(now)).Scan(&active); err != nil {
			return coreexecution.Lease{}, err
		}
		if active >= capacity.Project {
			return coreexecution.Lease{}, coreexecution.ErrCapacityExhausted
		}
	}
	lease := coreexecution.Lease{ExecutionID: executionID, Owner: owner, ExpiresAt: now.Add(ttl), FencingToken: token + 1}
	if _, err = tx.ExecContext(ctx, `UPDATE executions SET status = ?, updated_at = ?, version = version + 1, lease_owner = ?, lease_expires_at = ?, fencing_token = ? WHERE id = ?`, coreexecution.StatusRunning, timestamp(now), owner, timestamp(lease.ExpiresAt), lease.FencingToken, executionID); err != nil {
		return coreexecution.Lease{}, err
	}
	if err = insertEvent(ctx, tx, coreexecution.Event{ExecutionID: executionID, Type: "execution.claimed", Version: token + 1, OccurredAt: now, Data: map[string]any{"owner": owner, "fencing_token": token + 1}}); err != nil {
		return coreexecution.Lease{}, err
	}
	if err = tx.Commit(); err != nil {
		return coreexecution.Lease{}, err
	}
	return lease, nil
}

func (s *Store) RenewLease(ctx context.Context, lease coreexecution.Lease, ttl time.Duration, now time.Time) (coreexecution.Lease, error) {
	if !lease.ValidAt(now) {
		return coreexecution.Lease{}, coreexecution.ErrLeaseLost
	}
	lease.ExpiresAt = now.Add(ttl)
	result, err := s.db.ExecContext(ctx, `UPDATE executions SET lease_expires_at = ?, updated_at = ?, version = version + 1 WHERE id = ? AND status = ? AND lease_owner = ? AND fencing_token = ? AND lease_expires_at > ?`, timestamp(lease.ExpiresAt), timestamp(now), lease.ExecutionID, coreexecution.StatusRunning, lease.Owner, lease.FencingToken, timestamp(now))
	if err != nil {
		return coreexecution.Lease{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return coreexecution.Lease{}, err
	}
	if affected != 1 {
		return coreexecution.Lease{}, coreexecution.ErrLeaseLost
	}
	return lease, nil
}

func (s *Store) StartAttempt(ctx context.Context, value coreexecution.Attempt, lease coreexecution.Lease) (coreexecution.Attempt, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return coreexecution.Attempt{}, err
	}
	defer tx.Rollback()
	if err := assertLease(ctx, tx, lease, value.StartedAt); err != nil {
		return coreexecution.Attempt{}, err
	}
	if value.Number == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM execution_attempts WHERE execution_id = ?`, value.ExecutionID).Scan(&value.Number); err != nil {
			return coreexecution.Attempt{}, err
		}
	}
	environment, err := json.Marshal(value.Environment)
	if err != nil {
		return coreexecution.Attempt{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO execution_attempts (id, execution_id, number, status, provider, runner, environment_json, worktree_ref, sandbox_ref, lease_token, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, value.ID, value.ExecutionID, value.Number, value.Status, value.Provider, value.Runner, environment, value.WorktreeRef, value.SandboxRef, lease.FencingToken, timestamp(value.StartedAt))
	if err != nil {
		return coreexecution.Attempt{}, err
	}
	if err := insertEvent(ctx, tx, coreexecution.Event{ExecutionID: value.ExecutionID, AttemptID: value.ID, Type: "attempt.started", Version: lease.FencingToken, OccurredAt: value.StartedAt}); err != nil {
		return coreexecution.Attempt{}, err
	}
	if err := tx.Commit(); err != nil {
		return coreexecution.Attempt{}, err
	}
	return value, nil
}

func (s *Store) SaveExecutionCheckpoint(ctx context.Context, executionID string, checkpoint coreexecution.CheckpointReference, lease coreexecution.Lease, now time.Time) error {
	if executionID != lease.ExecutionID {
		return coreexecution.ErrLeaseLost
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := assertLease(ctx, tx, lease, now); err != nil {
		return err
	}
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE executions SET checkpoint_json = ?, updated_at = ?, version = version + 1 WHERE id = ?`, data, timestamp(now), executionID); err != nil {
		return err
	}
	if err := insertEvent(ctx, tx, coreexecution.Event{ExecutionID: executionID, Type: "execution.checkpointed", Version: lease.FencingToken, OccurredAt: now, Data: map[string]any{"checkpoint_id": checkpoint.ID, "version": checkpoint.Version}}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishAttempt(ctx context.Context, value coreexecution.Attempt, status coreexecution.Status, lease coreexecution.Lease, event coreexecution.Event) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := assertLease(ctx, tx, lease, value.FinishedAt); err != nil {
		return err
	}
	outcome, err := json.Marshal(value.Outcome)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE execution_attempts SET status = ?, finished_at = ?, outcome_json = ? WHERE id = ? AND execution_id = ? AND status = ? AND lease_token = ?`, value.Status, timestamp(value.FinishedAt), outcome, value.ID, value.ExecutionID, coreexecution.AttemptRunning, lease.FencingToken)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return coreexecution.ErrLeaseLost
	}
	result, err = tx.ExecContext(ctx, `UPDATE executions SET status = ?, updated_at = ?, version = version + 1, lease_owner = NULL, lease_expires_at = NULL WHERE id = ? AND lease_owner = ? AND fencing_token = ?`, status, timestamp(value.FinishedAt), value.ExecutionID, lease.Owner, lease.FencingToken)
	if err != nil {
		return err
	}
	affected, err = result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return coreexecution.ErrLeaseLost
	}
	event.Version = lease.FencingToken
	if event.OccurredAt.IsZero() {
		event.OccurredAt = value.FinishedAt
	}
	if err := insertEvent(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinalizeExecution(ctx context.Context, scope coreworkspace.Context, executionID string, status coreexecution.Status, event coreexecution.Event) error {
	if !status.Terminal() {
		return coreexecution.ErrInvalidTransition
	}
	scope = scope.Normalize()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current coreexecution.Status
	var version int64
	err = tx.QueryRowContext(ctx, `SELECT status, version FROM executions WHERE id = ? AND workspace_id = ? AND project_id = ?`, executionID, scope.WorkspaceID, scope.ProjectID).Scan(&current, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return coreexecution.ErrNotFound
	}
	if err != nil {
		return err
	}
	if current.Terminal() {
		return coreexecution.ErrInvalidTransition
	}
	now := event.OccurredAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	attemptStatus := coreexecution.AttemptLost
	if status == coreexecution.StatusCancelled {
		attemptStatus = coreexecution.AttemptCancelled
	}
	if _, err := tx.ExecContext(ctx, `UPDATE execution_attempts SET status = ?, finished_at = ? WHERE execution_id = ? AND status = ?`, attemptStatus, timestamp(now), executionID, coreexecution.AttemptRunning); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, updated_at = ?, lease_owner = NULL, lease_expires_at = NULL, fencing_token = fencing_token + 1, version = version + 1 WHERE id = ? AND workspace_id = ? AND project_id = ?`, status, timestamp(now), executionID, scope.WorkspaceID, scope.ProjectID); err != nil {
		return err
	}
	event.Version = version + 1
	event.OccurredAt = now
	if err := insertEvent(ctx, tx, event); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RequestExecutionStatus(ctx context.Context, scope coreworkspace.Context, executionID string, status coreexecution.Status, now time.Time) error {
	if status != coreexecution.StatusPaused && status != coreexecution.StatusQueued && status != coreexecution.StatusCancelled {
		return coreexecution.ErrInvalidTransition
	}
	scope = scope.Normalize()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current coreexecution.Status
	var token int64
	err = tx.QueryRowContext(ctx, `SELECT status, fencing_token FROM executions WHERE id = ? AND workspace_id = ? AND project_id = ?`, executionID, scope.WorkspaceID, scope.ProjectID).Scan(&current, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return coreexecution.ErrNotFound
	}
	if err != nil {
		return err
	}
	if current.Terminal() || (status == coreexecution.StatusQueued && current != coreexecution.StatusPaused) {
		return coreexecution.ErrInvalidTransition
	}
	paused, cancelled := nullableTimestamp(time.Time{}), nullableTimestamp(time.Time{})
	if status == coreexecution.StatusPaused {
		paused = timestamp(now)
	}
	if status == coreexecution.StatusCancelled {
		cancelled = timestamp(now)
	}
	attemptStatus := coreexecution.AttemptLost
	if status == coreexecution.StatusCancelled {
		attemptStatus = coreexecution.AttemptCancelled
	}
	if _, err := tx.ExecContext(ctx, `UPDATE execution_attempts SET status = ?, finished_at = ? WHERE execution_id = ? AND status = ?`, attemptStatus, timestamp(now), executionID, coreexecution.AttemptRunning); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE executions SET status = ?, updated_at = ?, paused_at = ?, cancelled_at = ?, lease_owner = NULL, lease_expires_at = NULL, fencing_token = fencing_token + 1, version = version + 1 WHERE id = ? AND workspace_id = ? AND project_id = ?`, status, timestamp(now), paused, cancelled, executionID, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return err
	}
	if err := insertEvent(ctx, tx, coreexecution.Event{ExecutionID: executionID, Type: "execution." + string(status), Version: token + 1, OccurredAt: now}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReconcileExpired(ctx context.Context, now time.Time) ([]coreexecution.Execution, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM executions WHERE status = ? AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?`, coreexecution.StatusRunning, timestamp(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE execution_attempts SET status = ?, finished_at = ? WHERE execution_id = ? AND status = ?`, coreexecution.AttemptLost, timestamp(now), id, coreexecution.AttemptRunning); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, paused_at = ?, updated_at = ?, lease_owner = NULL, lease_expires_at = NULL, fencing_token = fencing_token + 1, version = version + 1 WHERE id = ?`, coreexecution.StatusPaused, timestamp(now), timestamp(now), id); err != nil {
			return nil, err
		}
		if err := insertEvent(ctx, tx, coreexecution.Event{ExecutionID: id, Type: "execution.lease_expired", OccurredAt: now}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	values := make([]coreexecution.Execution, 0, len(ids))
	for _, id := range ids {
		value, err := s.getAny(ctx, id)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func (s *Store) ReadEvents(ctx context.Context, scope coreworkspace.Context, executionID string, afterID int64, limit int) ([]coreexecution.Event, error) {
	scope = scope.Normalize()
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT o.id, o.execution_id, o.attempt_id, o.type, o.version, o.occurred_at, o.data_json FROM execution_outbox o JOIN executions e ON e.id = o.execution_id WHERE o.execution_id = ? AND e.workspace_id = ? AND e.project_id = ? AND o.id > ? ORDER BY o.id LIMIT ?`, executionID, scope.WorkspaceID, scope.ProjectID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []coreexecution.Event
	for rows.Next() {
		var event coreexecution.Event
		var attempt, data sql.NullString
		var occurred string
		if err := rows.Scan(&event.ID, &event.ExecutionID, &attempt, &event.Type, &event.Version, &occurred, &data); err != nil {
			return nil, err
		}
		event.AttemptID = attempt.String
		var err error
		event.OccurredAt, err = parseTimestamp(occurred)
		if err != nil {
			return nil, err
		}
		if data.Valid {
			if err := json.Unmarshal([]byte(data.String), &event.Data); err != nil {
				return nil, err
			}
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Store) ReadOutbox(ctx context.Context, consumer string, limit int) ([]coreexecution.Event, error) {
	if strings.TrimSpace(consumer) == "" {
		return nil, fmt.Errorf("outbox consumer is required")
	}
	if limit <= 0 {
		limit = 100
	}
	var cursor int64
	if err := s.db.QueryRowContext(ctx, `SELECT last_event_id FROM execution_outbox_consumers WHERE consumer = ?`, consumer).Scan(&cursor); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, execution_id, attempt_id, type, version, occurred_at, data_json FROM execution_outbox WHERE id > ? ORDER BY id LIMIT ?`, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEvents(rows)
}

func (s *Store) AcknowledgeOutbox(ctx context.Context, consumer string, eventID int64, now time.Time) error {
	if strings.TrimSpace(consumer) == "" || eventID <= 0 {
		return fmt.Errorf("outbox consumer and event id are required")
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM execution_outbox WHERE id = ?`, eventID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("outbox event %d not found", eventID)
		}
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO execution_outbox_consumers (consumer, last_event_id, updated_at) VALUES (?, ?, ?) ON CONFLICT(consumer) DO UPDATE SET last_event_id = CASE WHEN excluded.last_event_id > execution_outbox_consumers.last_event_id THEN excluded.last_event_id ELSE execution_outbox_consumers.last_event_id END, updated_at = excluded.updated_at`, consumer, eventID, timestamp(now))
	return err
}

func (s *Store) getAny(ctx context.Context, id string) (coreexecution.Execution, error) {
	return scanExecution(s.db.QueryRowContext(ctx, `SELECT id, workspace_id, project_id, target_kind, task_id, run_id, status, priority, created_at, updated_at, paused_at, cancelled_at, version, environment_json, checkpoint_json FROM executions WHERE id = ?`, id))
}

func assertLease(ctx context.Context, tx *sql.Tx, lease coreexecution.Lease, now time.Time) error {
	var owner sql.NullString
	var expires sql.NullString
	var token int64
	err := tx.QueryRowContext(ctx, `SELECT lease_owner, lease_expires_at, fencing_token FROM executions WHERE id = ? AND status = ?`, lease.ExecutionID, coreexecution.StatusRunning).Scan(&owner, &expires, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return coreexecution.ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if !owner.Valid || owner.String != lease.Owner || token != lease.FencingToken || !expires.Valid {
		return coreexecution.ErrLeaseLost
	}
	expiration, err := parseTimestamp(expires.String)
	if err != nil {
		return err
	}
	if !expiration.After(now) {
		return coreexecution.ErrLeaseLost
	}
	return nil
}
func insertEvent(ctx context.Context, tx *sql.Tx, event coreexecution.Event) error {
	data, err := json.Marshal(event.Data)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO execution_outbox (execution_id, attempt_id, type, version, occurred_at, data_json) VALUES (?, ?, ?, ?, ?, ?)`, event.ExecutionID, nullableString(event.AttemptID), event.Type, event.Version, timestamp(event.OccurredAt), data)
	return err
}

func scanEvents(rows *sql.Rows) ([]coreexecution.Event, error) {
	var events []coreexecution.Event
	for rows.Next() {
		var event coreexecution.Event
		var attempt, data sql.NullString
		var occurred string
		if err := rows.Scan(&event.ID, &event.ExecutionID, &attempt, &event.Type, &event.Version, &occurred, &data); err != nil {
			return nil, err
		}
		event.AttemptID = attempt.String
		var err error
		event.OccurredAt, err = parseTimestamp(occurred)
		if err != nil {
			return nil, err
		}
		if data.Valid {
			if err := json.Unmarshal([]byte(data.String), &event.Data); err != nil {
				return nil, err
			}
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func scanAttempt(row interface{ Scan(...any) error }) (coreexecution.Attempt, error) {
	var value coreexecution.Attempt
	var provider, worktree, sandbox, finished, outcome sql.NullString
	var environment []byte
	var started string
	if err := row.Scan(&value.ID, &value.ExecutionID, &value.Number, &value.Status, &provider, &value.Runner, &environment, &worktree, &sandbox, &value.LeaseToken, &started, &finished, &outcome); err != nil {
		return coreexecution.Attempt{}, err
	}
	value.Provider = provider.String
	value.WorktreeRef = worktree.String
	value.SandboxRef = sandbox.String
	var err error
	value.StartedAt, err = parseTimestamp(started)
	if err != nil {
		return coreexecution.Attempt{}, err
	}
	if finished.Valid {
		value.FinishedAt, err = parseTimestamp(finished.String)
		if err != nil {
			return coreexecution.Attempt{}, err
		}
	}
	if err := json.Unmarshal(environment, &value.Environment); err != nil {
		return coreexecution.Attempt{}, err
	}
	if outcome.Valid {
		if err := json.Unmarshal([]byte(outcome.String), &value.Outcome); err != nil {
			return coreexecution.Attempt{}, err
		}
	}
	return value, nil
}
func scanExecution(row interface{ Scan(...any) error }) (coreexecution.Execution, error) {
	var value coreexecution.Execution
	var projectID string
	var created, updated string
	var paused, cancelled, checkpoint sql.NullString
	var environment []byte
	err := row.Scan(&value.ID, &value.Workspace.WorkspaceID, &projectID, &value.TargetKind, &value.TaskID, &value.RunID, &value.Status, &value.Priority, &created, &updated, &paused, &cancelled, &value.Version, &environment, &checkpoint)
	if errors.Is(err, sql.ErrNoRows) {
		return coreexecution.Execution{}, coreexecution.ErrNotFound
	}
	if err != nil {
		return coreexecution.Execution{}, err
	}
	value.Workspace.ProjectID = coreworkspace.ProjectID(projectID)
	value.CreatedAt, err = parseTimestamp(created)
	if err != nil {
		return value, err
	}
	value.UpdatedAt, err = parseTimestamp(updated)
	if err != nil {
		return value, err
	}
	if paused.Valid {
		value.PausedAt, err = parseTimestamp(paused.String)
		if err != nil {
			return value, err
		}
	}
	if cancelled.Valid {
		value.CancelledAt, err = parseTimestamp(cancelled.String)
		if err != nil {
			return value, err
		}
	}
	if err = json.Unmarshal(environment, &value.Environment); err != nil {
		return value, err
	}
	if checkpoint.Valid {
		var cp coreexecution.CheckpointReference
		if err = json.Unmarshal([]byte(checkpoint.String), &cp); err != nil {
			return value, err
		}
		value.Checkpoint = &cp
	}
	return value, nil
}
func timestamp(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
func nullableTimestamp(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return timestamp(value)
}
func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func parseTimestamp(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse execution timestamp: %w", err)
	}
	return parsed, nil
}
