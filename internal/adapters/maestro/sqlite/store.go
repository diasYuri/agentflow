package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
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
	store := &Store{db: db}
	if err := store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
PRAGMA busy_timeout = 5000;
PRAGMA journal_mode = WAL;
CREATE TABLE IF NOT EXISTS maestro_objectives (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_objectives_scope ON maestro_objectives(workspace_id, project_id, id);
CREATE TABLE IF NOT EXISTS maestro_plans (
 id TEXT PRIMARY KEY, objective_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_plans_objective ON maestro_plans(workspace_id, project_id, objective_id, id);
CREATE TABLE IF NOT EXISTS maestro_assignments (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_decisions (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_evaluations (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_engineering_changes (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_verification_reports (
 id TEXT PRIMARY KEY, change_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_verification_reports_change ON maestro_verification_reports(workspace_id, project_id, change_id, id);
CREATE TABLE IF NOT EXISTS maestro_engineering_deliveries (
 id TEXT PRIMARY KEY, change_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_engineering_deliveries_change ON maestro_engineering_deliveries(workspace_id, project_id, change_id, id);
CREATE TABLE IF NOT EXISTS maestro_harness_sessions (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_harness_sessions_scope ON maestro_harness_sessions(workspace_id, project_id, id);
CREATE TABLE IF NOT EXISTS maestro_harness_turns (
 id TEXT PRIMARY KEY, session_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_harness_turns_session ON maestro_harness_turns(workspace_id, project_id, session_id, id);
CREATE TABLE IF NOT EXISTS maestro_events (
 cursor INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '',
 aggregate_type TEXT NOT NULL, aggregate_id TEXT NOT NULL, aggregate_sequence INTEGER NOT NULL, value_json TEXT NOT NULL,
 UNIQUE(aggregate_type, aggregate_id, aggregate_sequence)
);
CREATE INDEX IF NOT EXISTS idx_maestro_events_scope_cursor ON maestro_events(workspace_id, project_id, cursor);
CREATE TABLE IF NOT EXISTS maestro_outbox_consumers (
 consumer TEXT PRIMARY KEY, cursor INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS maestro_traces (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', task_class TEXT NOT NULL,
 provider TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', occurred_at TEXT NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_traces_scorecard ON maestro_traces(workspace_id, project_id, task_class, provider, model, occurred_at);
CREATE TABLE IF NOT EXISTS maestro_routing_decisions (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', task_class TEXT NOT NULL,
 created_at TEXT NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_routing_decisions_scope ON maestro_routing_decisions(workspace_id, project_id, task_class, created_at);
CREATE TABLE IF NOT EXISTS maestro_trace_evaluations (
 id TEXT PRIMARY KEY, trace_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maestro_trace_evaluations_trace ON maestro_trace_evaluations(workspace_id, project_id, trace_id, created_at);
CREATE TABLE IF NOT EXISTS maestro_evaluation_datasets (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_replays (
 id TEXT PRIMARY KEY, dataset_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_harness_change_proposals (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', version INTEGER NOT NULL, value_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS maestro_scorecards (
 workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', task_class TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL,
 PRIMARY KEY (workspace_id, project_id, task_class, provider, model)
);
`)
	return err
}
