package daemon

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

//go:linkname sqlDrivers database/sql.drivers
var sqlDrivers map[string]driver.Driver

var scriptedStoreDriverCounter int64

type scriptedStoreDB struct {
	queries   []scriptedQuery
	execHook  func(query string, args []driver.NamedValue) error
	closeHook func()
}

type scriptedQuery struct {
	match string
	rows  driver.Rows
	err   error
}

type scriptedStoreDriver struct {
	script *scriptedStoreDB
}

func (d scriptedStoreDriver) Open(string) (driver.Conn, error) {
	return &scriptedStoreConn{script: d.script}, nil
}

type scriptedStoreConn struct {
	script *scriptedStoreDB
}

func (c *scriptedStoreConn) Close() error {
	if c.script != nil && c.script.closeHook != nil {
		c.script.closeHook()
	}
	return nil
}
func (c *scriptedStoreConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transactions are not supported")
}
func (c *scriptedStoreConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare is not supported")
}
func (c *scriptedStoreConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.script != nil && c.script.execHook != nil {
		if err := c.script.execHook(query, args); err != nil {
			return nil, err
		}
	}
	return driver.RowsAffected(1), nil
}
func (c *scriptedStoreConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.script != nil {
		for _, scenario := range c.script.queries {
			if strings.Contains(query, scenario.match) {
				if scenario.err != nil {
					return nil, scenario.err
				}
				return scenario.rows, nil
			}
		}
	}
	return nil, fmt.Errorf("unexpected query: %s", query)
}

type scriptedRows struct {
	columns     []string
	values      [][]driver.Value
	index       int
	terminalErr error
}

func (r *scriptedRows) Columns() []string { return r.columns }
func (r *scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		if r.terminalErr != nil {
			return r.terminalErr
		}
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}

func newScriptedRows(columns []string, values [][]driver.Value, terminalErr error) driver.Rows {
	return &scriptedRows{columns: columns, values: values, terminalErr: terminalErr}
}

func newScriptedStore(t *testing.T, script *scriptedStoreDB) *SQLiteRunStore {
	t.Helper()
	name := fmt.Sprintf("scripted-store-%d", atomic.AddInt64(&scriptedStoreDriverCounter, 1))
	sql.Register(name, scriptedStoreDriver{script: script})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return &SQLiteRunStore{db: db}
}

type scriptedDefinitionRow struct {
	ID        any
	Name      any
	SpecJSON  any
	CreatedAt any
	UpdatedAt any
}

func (r scriptedDefinitionRow) values() []driver.Value {
	return []driver.Value{r.ID, r.Name, r.SpecJSON, r.CreatedAt, r.UpdatedAt}
}

type scriptedRunRow struct {
	ID              any
	Workflow        any
	RunDir          any
	Status          any
	StartedAt       any
	FinishedAt      any
	Error           any
	CurrentStep     any
	CompletedSteps  any
	PendingSteps    any
	TotalSteps      any
	TerminalError   any
	FailureReason   any
	RecentEvents    any
	PausedAt        any
	ApprovalAt      any
	PauseReason     any
	ApprovalNodeID  any
	ApprovalMessage any
	ResumeCount     any
	RequestJSON     any
	Tag             any
	Priority        any
	QueuedAt        any
	ResumeQueued    any
	Source          any
	WorkspaceID     any
	ProjectID       any
	ProjectName     any
}

func (r scriptedRunRow) values() []driver.Value {
	return []driver.Value{
		r.ID, r.Workflow, r.RunDir, r.Status,
		r.StartedAt, r.FinishedAt, r.Error,
		r.CurrentStep, r.CompletedSteps, r.PendingSteps,
		r.TotalSteps, r.TerminalError, r.FailureReason, r.RecentEvents,
		r.PausedAt, r.ApprovalAt, r.PauseReason, r.ApprovalNodeID, r.ApprovalMessage, r.ResumeCount, r.RequestJSON, r.Tag,
		r.Priority, r.QueuedAt, r.ResumeQueued,
		r.Source,
		r.WorkspaceID, r.ProjectID, r.ProjectName,
	}
}

type stubRowScanner struct {
	values []any
	err    error
}

func (s stubRowScanner) Scan(dest ...any) error {
	if s.err != nil {
		return s.err
	}
	for i := range dest {
		switch target := dest[i].(type) {
		case *string:
			*target = s.values[i].(string)
		default:
			return fmt.Errorf("unsupported scan target %T", dest[i])
		}
	}
	return nil
}

func TestSQLiteRunStoreShouldPersistAndReloadRuns(t *testing.T) {
	dir := testTempDir(t)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	startedAt := time.Date(2024, 2, 20, 15, 4, 5, 123456789, time.UTC)
	secondStartedAt := startedAt.Add(-time.Hour)
	request := &RunWorkflowRequest{
		WorkflowRef: "alpha",
		WorkingDir:  dir,
		Inputs: map[string]any{
			"name": "alpha",
		},
	}
	firstRun := WorkflowRun{
		ID:              "run-1",
		Workflow:        "alpha",
		RunDir:          filepath.Join(dir, "runs", "run-1"),
		Status:          corerun.RunFailed,
		StartedAt:       startedAt,
		FinishedAt:      startedAt.Add(5 * time.Minute),
		PausedAt:        startedAt.Add(2 * time.Minute),
		ApprovalAt:      startedAt.Add(3 * time.Minute),
		PauseReason:     "waiting for approval",
		ApprovalNodeID:  "approval-node",
		ApprovalMessage: "approve the run",
		ResumeCount:     2,
		CurrentStep:     "step-2",
		CompletedSteps:  []string{"step-1"},
		PendingSteps:    []string{"step-3"},
		TotalSteps:      3,
		Error:           "node failed",
		TerminalError:   "node failed",
		FailureReason:   "node failed",
		RecentEvents:    []string{"started", "failed"},
		Tag:             "release-1",
		Priority:        7,
		QueuedAt:        startedAt.Add(-10 * time.Minute),
		ResumeQueued:    true,
		Request:         request,
	}
	if err := store.UpsertRun(context.Background(), firstRun); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertRun(context.Background(), WorkflowRun{
		ID:              firstRun.ID,
		Workflow:        firstRun.Workflow,
		RunDir:          firstRun.RunDir,
		Status:          firstRun.Status,
		StartedAt:       firstRun.StartedAt,
		FinishedAt:      firstRun.FinishedAt,
		PausedAt:        firstRun.PausedAt,
		ApprovalAt:      firstRun.ApprovalAt,
		PauseReason:     firstRun.PauseReason,
		ApprovalNodeID:  firstRun.ApprovalNodeID,
		ApprovalMessage: firstRun.ApprovalMessage,
		ResumeCount:     firstRun.ResumeCount,
		CurrentStep:     "step-3",
		CompletedSteps:  firstRun.CompletedSteps,
		PendingSteps:    firstRun.PendingSteps,
		TotalSteps:      firstRun.TotalSteps,
		Error:           firstRun.Error,
		TerminalError:   firstRun.TerminalError,
		FailureReason:   firstRun.FailureReason,
		RecentEvents:    firstRun.RecentEvents,
		Tag:             firstRun.Tag,
		Priority:        8,
		QueuedAt:        firstRun.QueuedAt,
		Request:         &RunWorkflowRequest{WorkflowRef: "alpha", WorkingDir: dir, Inputs: map[string]any{"bad": make(chan int)}},
		ResumeQueued:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertRun(context.Background(), WorkflowRun{
		ID:           "run-2",
		Workflow:     "beta",
		RunDir:       filepath.Join(dir, "runs", "run-2"),
		Status:       corerun.RunQueued,
		StartedAt:    secondStartedAt,
		ResumeQueued: false,
	}); err != nil {
		t.Fatal(err)
	}

	runs, err := store.LoadRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs, got %d", len(runs))
	}
	if runs[0].ID != "run-1" || runs[1].ID != "run-2" {
		t.Fatalf("expected runs ordered by started_at desc, got %#v", runs)
	}
	if runs[0].Request == nil || runs[0].Request.WorkflowRef != "alpha" || runs[0].Request.WorkingDir != dir {
		t.Fatalf("expected original request to survive marshal failure, got %#v", runs[0].Request)
	}
	if got := runs[0].Request.Inputs["name"]; got != "alpha" {
		t.Fatalf("expected request inputs to round-trip, got %#v", runs[0].Request.Inputs)
	}
	if runs[0].CurrentStep != "step-3" || runs[0].Priority != 8 {
		t.Fatalf("expected updated fields to persist, got %#v", runs[0])
	}
	if runs[0].PausedAt.IsZero() || runs[0].ApprovalAt.IsZero() || runs[0].QueuedAt.IsZero() || runs[0].FinishedAt.IsZero() {
		t.Fatalf("expected timestamp fields to round-trip, got %#v", runs[0])
	}
	if !runs[0].ResumeQueued {
		t.Fatalf("expected resume queued to round-trip, got %#v", runs[0])
	}
	if len(runs[0].CompletedSteps) != 1 || runs[0].CompletedSteps[0] != "step-1" {
		t.Fatalf("expected completed steps to round-trip, got %#v", runs[0].CompletedSteps)
	}
	if len(runs[0].RecentEvents) != 2 || runs[0].RecentEvents[1] != "failed" {
		t.Fatalf("expected recent events to round-trip, got %#v", runs[0].RecentEvents)
	}
	if runs[1].Request != nil || runs[1].ResumeQueued {
		t.Fatalf("expected optional fields to stay empty on the second run, got %#v", runs[1])
	}
	if !runs[1].StartedAt.Equal(secondStartedAt.UTC()) {
		t.Fatalf("expected second run start time to round-trip, got %v", runs[1].StartedAt)
	}
}

func TestOpenSQLiteRunStoreShouldHandleInvalidPathsAndExistingSchemas(t *testing.T) {
	t.Run("should_return_error_when_path_is_empty", func(t *testing.T) {
		if _, err := OpenSQLiteRunStore(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "sqlite path is required") {
			t.Fatalf("expected empty path error, got %v", err)
		}
	})

	t.Run("should_return_error_when_sqlite_driver_is_missing", func(t *testing.T) {
		driver, ok := sqlDrivers["sqlite"]
		if !ok {
			t.Fatal("expected sqlite driver to be registered")
		}
		delete(sqlDrivers, "sqlite")
		t.Cleanup(func() {
			sqlDrivers["sqlite"] = driver
		})

		dir := testTempDir(t)
		if _, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite")); err == nil || !strings.Contains(err.Error(), `sql: unknown driver "sqlite"`) {
			t.Fatalf("expected missing driver error, got %v", err)
		}
	})

	t.Run("should_return_error_when_parent_is_not_directory", func(t *testing.T) {
		dir := testTempDir(t)
		parent := filepath.Join(dir, "parent-file")
		if err := os.WriteFile(parent, []byte("blocked"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenSQLiteRunStore(context.Background(), filepath.Join(parent, "agentflowd.sqlite")); err == nil {
			t.Fatal("expected mkdir failure when parent path is a file")
		}
	})

	t.Run("should_return_error_when_opening_read_only_database", func(t *testing.T) {
		dir := testTempDir(t)
		dbPath := filepath.Join(dir, "agentflowd.sqlite")
		if err := os.WriteFile(dbPath, []byte{}, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(dbPath, 0o644)
		})
		if _, err := OpenSQLiteRunStore(context.Background(), dbPath); err == nil {
			t.Fatal("expected opening a read-only database to fail during migration")
		}
	})

	t.Run("should_ignore_duplicate_columns_when_reopening_existing_schema", func(t *testing.T) {
		dir := testTempDir(t)
		dbPath := filepath.Join(dir, "agentflowd.sqlite")
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		createSchema := `
CREATE TABLE workflow_runs (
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
CREATE TABLE workflow_definitions (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	spec_json TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`
		if _, err := db.Exec(createSchema); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}

		store, err := OpenSQLiteRunStore(context.Background(), dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("should_return_error_when_pragmas_fail", func(t *testing.T) {
		store := newScriptedStore(t, &scriptedStoreDB{
			execHook: func(query string, _ []driver.NamedValue) error {
				if strings.Contains(query, "PRAGMA busy_timeout") {
					return errors.New("pragma failed")
				}
				return nil
			},
		})
		if err := store.migrate(context.Background()); err == nil || !strings.Contains(err.Error(), "pragma failed") {
			t.Fatalf("expected pragma failure, got %v", err)
		}
	})

	t.Run("should_close_database_when_migration_fails", func(t *testing.T) {
		sqliteDriver, ok := sqlDrivers["sqlite"]
		if !ok {
			t.Fatal("expected sqlite driver to be registered")
		}
		closed := int32(0)
		script := &scriptedStoreDB{
			execHook: func(query string, _ []driver.NamedValue) error {
				if strings.Contains(query, "PRAGMA busy_timeout") {
					return errors.New("pragma failed")
				}
				return nil
			},
			closeHook: func() {
				atomic.AddInt32(&closed, 1)
			},
		}
		sqlDrivers["sqlite"] = scriptedStoreDriver{script: script}
		t.Cleanup(func() {
			sqlDrivers["sqlite"] = sqliteDriver
		})

		dir := testTempDir(t)
		if _, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite")); err == nil || !strings.Contains(err.Error(), "pragma failed") {
			t.Fatalf("expected migration failure, got %v", err)
		}
		if atomic.LoadInt32(&closed) == 0 {
			t.Fatal("expected database connection to be closed after migration failure")
		}
	})

	t.Run("should_return_error_when_create_table_fails", func(t *testing.T) {
		store := newScriptedStore(t, &scriptedStoreDB{
			execHook: func(query string, _ []driver.NamedValue) error {
				if strings.Contains(query, "CREATE TABLE IF NOT EXISTS workflow_runs") {
					return errors.New("create table failed")
				}
				return nil
			},
		})
		if err := store.migrate(context.Background()); err == nil || !strings.Contains(err.Error(), "create table failed") {
			t.Fatalf("expected create-table failure, got %v", err)
		}
	})

	t.Run("should_return_error_when_alter_table_fails", func(t *testing.T) {
		store := newScriptedStore(t, &scriptedStoreDB{
			execHook: func(query string, _ []driver.NamedValue) error {
				if strings.Contains(query, "ALTER TABLE workflow_runs ADD COLUMN") {
					return errors.New("alter failed")
				}
				return nil
			},
		})
		if err := store.migrate(context.Background()); err == nil || !strings.Contains(err.Error(), "alter failed") {
			t.Fatalf("expected alter failure, got %v", err)
		}
	})
}

func TestSQLiteRunStoreShouldScanWorkflowDefinitionRecord(t *testing.T) {
	valid := scriptedDefinitionRow{
		ID:        "def-1",
		Name:      "demo",
		SpecJSON:  `{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`,
		CreatedAt: "2024-02-20T15:04:05.123456789Z",
		UpdatedAt: "2024-02-20T16:04:05.123456789Z",
	}
	tests := []struct {
		name      string
		scanner   rowScanner
		wantErr   string
		wantExist bool
	}{
		{
			name:    "should_return_os_not_exist_when_no_rows",
			scanner: stubRowScanner{err: sql.ErrNoRows},
			wantErr: "file does not exist",
		},
		{
			name:    "should_return_error_when_scan_fails",
			scanner: stubRowScanner{err: errors.New("scan failed")},
			wantErr: "scan failed",
		},
		{
			name:    "should_return_error_when_created_at_is_invalid",
			scanner: stubRowScanner{values: []any{"def-1", "demo", valid.SpecJSON, "not-a-time", valid.UpdatedAt}},
			wantErr: "parse created_at for workflow definition \"def-1\"",
		},
		{
			name:    "should_return_error_when_updated_at_is_invalid",
			scanner: stubRowScanner{values: []any{"def-1", "demo", valid.SpecJSON, valid.CreatedAt, "not-a-time"}},
			wantErr: "parse updated_at for workflow definition \"def-1\"",
		},
		{
			name:      "should_return_record_when_row_is_valid",
			scanner:   stubRowScanner{values: []any{valid.ID, valid.Name, valid.SpecJSON, valid.CreatedAt, valid.UpdatedAt}},
			wantExist: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			record, err := scanWorkflowDefinitionRecord(tc.scanner)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if record.ID != valid.ID || record.Name != valid.Name {
				t.Fatalf("unexpected record: %#v", record)
			}
		})
	}
}

func TestSQLiteRunStoreShouldLoadAndLookupWorkflowDefinitions(t *testing.T) {
	t.Run("should_load_definitions_and_report_query_and_row_errors", func(t *testing.T) {
		validRows := []driver.Value{
			"def-1",
			"demo",
			`{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`,
			"2024-02-20T15:04:05.123456789Z",
			"2024-02-20T16:04:05.123456789Z",
		}
		tests := []struct {
			name   string
			script *scriptedStoreDB
			want   string
		}{
			{
				name: "should_return_error_when_query_fails",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", err: errors.New("query failed")}},
				},
				want: "query failed",
			},
			{
				name: "should_return_error_when_row_scan_fails",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{struct{}{}, "demo", "{}", "2024-02-20T15:04:05Z", "2024-02-20T16:04:05Z"}}, nil)}},
				},
				want: "unsupported",
			},
			{
				name: "should_return_error_when_created_at_is_invalid",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{"def-1", "demo", "{}", "not-a-time", "2024-02-20T16:04:05Z"}}, nil)}},
				},
				want: "parse created_at for workflow definition \"def-1\"",
			},
			{
				name: "should_return_error_when_updated_at_is_invalid",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{"def-1", "demo", "{}", "2024-02-20T15:04:05Z", "not-a-time"}}, nil)}},
				},
				want: "parse updated_at for workflow definition \"def-1\"",
			},
			{
				name: "should_return_error_when_rows_report_error",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{validRows}, errors.New("rows failed"))}},
				},
				want: "rows failed",
			},
			{
				name: "should_load_valid_records",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "FROM workflow_definitions", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{validRows}, nil)}},
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				store := newScriptedStore(t, tc.script)
				records, err := store.LoadWorkflowDefinitions(context.Background())
				if tc.want != "" {
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("expected error containing %q, got %v", tc.want, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(records) != 1 || records[0].ID != "def-1" || records[0].Name != "demo" {
					t.Fatalf("unexpected records: %#v", records)
				}
			})
		}
	})

	t.Run("should_trim_id_when_loading_definition_by_id", func(t *testing.T) {
		dir := testTempDir(t)
		store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
		}()

		_, err = store.db.Exec(`
INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)`,
			"def-1",
			"demo",
			`{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`,
			"2024-02-20T15:04:05.123456789Z",
			"2024-02-20T16:04:05.123456789Z",
		)
		if err != nil {
			t.Fatal(err)
		}

		record, err := store.GetWorkflowDefinition(context.Background(), "  def-1  ")
		if err != nil {
			t.Fatal(err)
		}
		if record.ID != "def-1" || record.Name != "demo" {
			t.Fatalf("unexpected record: %#v", record)
		}
	})

	t.Run("should_load_by_name_and_report_duplicate_and_rows_errors", func(t *testing.T) {
		validRows := []driver.Value{
			"def-1",
			"demo",
			`{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`,
			"2024-02-20T15:04:05.123456789Z",
			"2024-02-20T16:04:05.123456789Z",
		}
		tests := []struct {
			name   string
			script *scriptedStoreDB
			want   string
		}{
			{
				name: "should_return_error_when_query_fails",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", err: errors.New("name query failed")}},
				},
				want: "name query failed",
			},
			{
				name: "should_return_os_not_exist_when_no_rows",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, nil, nil)}},
				},
				want: "file does not exist",
			},
			{
				name: "should_return_record_when_one_row_matches",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{validRows}, nil)}},
				},
			},
			{
				name: "should_return_error_when_row_scan_fails",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{struct{}{}, "demo", "{}", "2024-02-20T15:04:05Z", "2024-02-20T16:04:05Z"}}, nil)}},
				},
				want: "unsupported",
			},
			{
				name: "should_return_error_when_created_at_is_invalid",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{"def-1", "demo", "{}", "not-a-time", "2024-02-20T16:04:05Z"}}, nil)}},
				},
				want: "parse created_at for workflow definition \"def-1\"",
			},
			{
				name: "should_return_error_when_updated_at_is_invalid",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{{"def-1", "demo", "{}", "2024-02-20T15:04:05Z", "not-a-time"}}, nil)}},
				},
				want: "parse updated_at for workflow definition \"def-1\"",
			},
			{
				name: "should_return_error_when_rows_report_error",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{validRows}, errors.New("rows failed"))}},
				},
				want: "rows failed",
			},
			{
				name: "should_return_error_when_duplicate_names_exist",
				script: &scriptedStoreDB{
					queries: []scriptedQuery{{match: "WHERE name = ?", rows: newScriptedRows([]string{"id", "name", "spec_json", "created_at", "updated_at"}, [][]driver.Value{validRows, validRows}, nil)}},
				},
				want: "duplicate workflow definition name",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				store := newScriptedStore(t, tc.script)
				record, err := store.GetWorkflowDefinitionByName(context.Background(), "  demo  ")
				if tc.want != "" {
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("expected error containing %q, got %v", tc.want, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if record.ID != "def-1" || record.Name != "demo" {
					t.Fatalf("unexpected record: %#v", record)
				}
			})
		}
	})
}

func TestSQLiteRunStoreShouldReportLoadRunErrors(t *testing.T) {
	runColumns := []string{"id", "workflow", "run_dir", "status", "started_at", "finished_at", "error", "current_step", "completed_steps", "pending_steps", "total_steps", "terminal_error", "failure_reason", "recent_events", "paused_at", "approval_at", "pause_reason", "approval_node_id", "approval_message", "resume_count", "request_json", "tag", "priority", "queued_at", "resume_queued", "source", "workspace_id", "project_id", "project_name"}
	validRun := scriptedRunRow{
		ID:              "run-1",
		Workflow:        "alpha",
		RunDir:          "/tmp/run-1",
		Status:          string(corerun.RunSuccess),
		StartedAt:       "2024-02-20T15:04:05.123456789Z",
		FinishedAt:      "2024-02-20T16:04:05.123456789Z",
		Error:           "node failed",
		CurrentStep:     "step-2",
		CompletedSteps:  `["step-1"]`,
		PendingSteps:    `["step-3"]`,
		TotalSteps:      int64(3),
		TerminalError:   "node failed",
		FailureReason:   "node failed",
		RecentEvents:    `["started","failed"]`,
		PausedAt:        "2024-02-20T15:34:05.123456789Z",
		ApprovalAt:      "2024-02-20T15:44:05.123456789Z",
		PauseReason:     "waiting",
		ApprovalNodeID:  "approval-node",
		ApprovalMessage: "approve it",
		ResumeCount:     int64(2),
		RequestJSON:     `{"workflow_ref":"alpha","working_dir":"/tmp","inputs":{"name":"alpha"}}`,
		Tag:             "release-1",
		Priority:        int64(7),
		QueuedAt:        "2024-02-20T15:24:05.123456789Z",
		ResumeQueued:    int64(1),
		Source:          string(corerun.SourceWorkflow),
		WorkspaceID:     "default",
	}
	tests := []struct {
		name   string
		script *scriptedStoreDB
		want   string
	}{
		{
			name: "should_return_error_when_query_fails",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", err: errors.New("query failed")}},
			},
			want: "query failed",
		},
		{
			name: "should_return_error_when_scan_fails",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{struct{}{}, "alpha", "/tmp/run-1", string(corerun.RunSuccess), validRun.StartedAt, validRun.FinishedAt, validRun.Error, validRun.CurrentStep, validRun.CompletedSteps, validRun.PendingSteps, validRun.TotalSteps, validRun.TerminalError, validRun.FailureReason, validRun.RecentEvents, validRun.PausedAt, validRun.ApprovalAt, validRun.PauseReason, validRun.ApprovalNodeID, validRun.ApprovalMessage, validRun.ResumeCount, validRun.RequestJSON, validRun.Tag, validRun.Priority, validRun.QueuedAt, validRun.ResumeQueued, validRun.Source, validRun.WorkspaceID, nil, nil}}, nil)}},
			},
			want: "unsupported",
		},
		{
			name: "should_return_error_when_started_at_is_invalid",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{"run-1", "alpha", "/tmp/run-1", string(corerun.RunSuccess), "not-a-time", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, string(corerun.SourceWorkflow), "default", nil, nil}}, nil)}},
			},
			want: "parse started_at for run \"run-1\"",
		},
		{
			name: "should_return_error_when_queued_at_is_invalid",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{"run-1", "alpha", "/tmp/run-1", string(corerun.RunSuccess), validRun.StartedAt, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "not-a-time", nil, string(corerun.SourceWorkflow), "default", nil, nil}}, nil)}},
			},
			want: "parse queued_at for run \"run-1\"",
		},
		{
			name: "should_return_error_when_finished_at_is_invalid",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{"run-1", "alpha", "/tmp/run-1", string(corerun.RunSuccess), validRun.StartedAt, "not-a-time", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, string(corerun.SourceWorkflow), "default", nil, nil}}, nil)}},
			},
			want: "parse finished_at for run \"run-1\"",
		},
		{
			name: "should_return_error_when_paused_at_is_invalid",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{"run-1", "alpha", "/tmp/run-1", string(corerun.RunSuccess), validRun.StartedAt, validRun.FinishedAt, nil, nil, nil, nil, nil, nil, nil, nil, "not-a-time", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, string(corerun.SourceWorkflow), "default", nil, nil}}, nil)}},
			},
			want: "parse paused_at for run \"run-1\"",
		},
		{
			name: "should_return_error_when_approval_at_is_invalid",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{{"run-1", "alpha", "/tmp/run-1", string(corerun.RunSuccess), validRun.StartedAt, validRun.FinishedAt, nil, nil, nil, nil, nil, nil, nil, nil, validRun.PausedAt, "not-a-time", nil, nil, nil, nil, nil, nil, nil, nil, nil, string(corerun.SourceWorkflow), "default", nil, nil}}, nil)}},
			},
			want: "parse approval_at for run \"run-1\"",
		},
		{
			name: "should_return_error_when_rows_report_error",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{validRun.values()}, errors.New("rows failed"))}},
			},
			want: "rows failed",
		},
		{
			name: "should_load_valid_rows",
			script: &scriptedStoreDB{
				queries: []scriptedQuery{{match: "FROM workflow_runs", rows: newScriptedRows(runColumns, [][]driver.Value{validRun.values()}, nil)}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := newScriptedStore(t, tc.script)
			runs, err := store.LoadRuns(context.Background())
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected error containing %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(runs) != 1 {
				t.Fatalf("expected one run, got %#v", runs)
			}
			got := runs[0]
			if got.ID != "run-1" || got.Workflow != "alpha" || got.CurrentStep != "step-2" || got.ResumeCount != 2 || got.Priority != 7 {
				t.Fatalf("unexpected run: %#v", got)
			}
			if !got.ResumeQueued || got.Request == nil || got.Request.WorkflowRef != "alpha" {
				t.Fatalf("expected request and resume queued flag to round-trip, got %#v", got)
			}
			if len(got.CompletedSteps) != 1 || got.CompletedSteps[0] != "step-1" {
				t.Fatalf("expected completed steps to round-trip, got %#v", got.CompletedSteps)
			}
		})
	}
}
