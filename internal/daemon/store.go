package daemon

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type rowScanner interface {
	Scan(dest ...any) error
}

type RunStore interface {
	LoadRuns(ctx context.Context) ([]WorkflowRun, error)
	UpsertRun(ctx context.Context, run WorkflowRun) error
	Close() error
}

type SQLiteRunStore struct {
	db *sql.DB
}

func OpenSQLiteRunStore(ctx context.Context, path string) (*SQLiteRunStore, error) {
	if path == "" {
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
	store := &SQLiteRunStore{db: db}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *SQLiteRunStore) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS workflow_runs (
	id TEXT PRIMARY KEY,
	workflow TEXT NOT NULL,
	run_dir TEXT NOT NULL,
	status TEXT NOT NULL,
	started_at TEXT NOT NULL,
	finished_at TEXT,
	error TEXT,
	current_step TEXT,
	completed_steps TEXT,
	pending_steps TEXT,
	total_steps INTEGER,
	terminal_error TEXT,
	failure_reason TEXT,
	recent_events TEXT,
	paused_at TEXT,
	approval_at TEXT,
	pause_reason TEXT,
	approval_node_id TEXT,
	approval_message TEXT,
	resume_count INTEGER,
	request_json TEXT,
	tag TEXT,
	priority INTEGER,
	queued_at TEXT,
	resume_queued INTEGER
);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_started_at ON workflow_runs(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_status ON workflow_runs(status);
CREATE TABLE IF NOT EXISTS workflow_definitions (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	spec_json TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_workflow_definitions_name ON workflow_definitions(name);
CREATE INDEX IF NOT EXISTS idx_workflow_definitions_updated_at ON workflow_definitions(updated_at DESC);
`)
	if err != nil {
		return err
	}
	cols := []string{
		"current_step TEXT",
		"completed_steps TEXT",
		"pending_steps TEXT",
		"total_steps INTEGER",
		"terminal_error TEXT",
		"failure_reason TEXT",
		"recent_events TEXT",
		"paused_at TEXT",
		"approval_at TEXT",
		"pause_reason TEXT",
		"approval_node_id TEXT",
		"approval_message TEXT",
		"resume_count INTEGER",
		"request_json TEXT",
		"tag TEXT",
		"priority INTEGER",
		"queued_at TEXT",
		"resume_queued INTEGER",
	}
	for _, col := range cols {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE workflow_runs ADD COLUMN `+col); err != nil {
			if !isDuplicateColumnError(err) {
				return err
			}
		}
	}
	return nil
}

func isDuplicateColumnError(err error) bool {
	return err != nil && containsIgnoreCase(err.Error(), "duplicate column name")
}

func (s *SQLiteRunStore) Close() error {
	return s.db.Close()
}
