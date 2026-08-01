package daemon

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/workflow"
)

var scriptedWorkflowDriverCounter int64

type scriptedWorkflowDB struct {
	lookupByID   map[string]WorkflowDefinitionRecord
	lookupByName map[string]WorkflowDefinitionRecord
	list         []WorkflowDefinitionRecord
	beginErr     error
	execErr      error
	commitErr    error
	rollbackErr  error
	execCheck    func(query string, args []driver.NamedValue) error
}

type scriptedWorkflowDriver struct{ script *scriptedWorkflowDB }

func (d scriptedWorkflowDriver) Open(string) (driver.Conn, error) {
	return &scriptedWorkflowConn{script: d.script}, nil
}

type scriptedWorkflowConn struct{ script *scriptedWorkflowDB }

func (c *scriptedWorkflowConn) Close() error { return nil }
func (c *scriptedWorkflowConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *scriptedWorkflowConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare not supported")
}
func (c *scriptedWorkflowConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	if c.script.beginErr != nil {
		return nil, c.script.beginErr
	}
	return &scriptedWorkflowTx{script: c.script}, nil
}
func (c *scriptedWorkflowConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return executeWorkflowScript(c.script, query, args)
}
func (c *scriptedWorkflowConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) > 0 {
		key := strings.TrimSpace(fmt.Sprint(args[0].Value))
		switch {
		case strings.Contains(query, "WHERE id = ?"):
			if rec, ok := c.script.lookupByID[key]; ok {
				return rowsForWorkflowDefinitions([]WorkflowDefinitionRecord{rec}), nil
			}
		case strings.Contains(query, "WHERE name = ?"):
			if rec, ok := c.script.lookupByName[key]; ok {
				return rowsForWorkflowDefinitions([]WorkflowDefinitionRecord{rec}), nil
			}
		}
	}
	if len(c.script.list) > 0 && strings.Contains(query, "FROM workflow_definitions") {
		return rowsForWorkflowDefinitions(c.script.list), nil
	}
	return rowsForWorkflowDefinitions(nil), nil
}
func (c *scriptedWorkflowConn) PrepareContext(context.Context, string) (driver.Stmt, error) {
	return &scriptedWorkflowStmt{script: c.script}, nil
}

type scriptedWorkflowStmt struct{ script *scriptedWorkflowDB }

func (s *scriptedWorkflowStmt) Close() error  { return nil }
func (s *scriptedWorkflowStmt) NumInput() int { return -1 }
func (s *scriptedWorkflowStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}
func (s *scriptedWorkflowStmt) Query([]driver.Value) (driver.Rows, error) {
	return rowsForWorkflowDefinitions(nil), nil
}
func (s *scriptedWorkflowStmt) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return executeWorkflowScript(s.script, query, args)
}
func (s *scriptedWorkflowStmt) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return rowsForWorkflowDefinitions(nil), nil
}

type scriptedWorkflowTx struct{ script *scriptedWorkflowDB }

func (tx *scriptedWorkflowTx) Commit() error   { return tx.script.commitErr }
func (tx *scriptedWorkflowTx) Rollback() error { return tx.script.rollbackErr }

func executeWorkflowScript(script *scriptedWorkflowDB, query string, args []driver.NamedValue) (driver.Result, error) {
	if script.execCheck != nil {
		if err := script.execCheck(query, args); err != nil {
			return nil, err
		}
	}
	if script.execErr != nil {
		return nil, script.execErr
	}
	return driver.RowsAffected(1), nil
}

type scriptedWorkflowRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func (r *scriptedWorkflowRows) Columns() []string { return r.columns }
func (r *scriptedWorkflowRows) Close() error      { return nil }
func (r *scriptedWorkflowRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}

func rowsForWorkflowDefinitions(records []WorkflowDefinitionRecord) driver.Rows {
	values := make([][]driver.Value, 0, len(records))
	for _, record := range records {
		values = append(values, []driver.Value{record.ID, record.Name, record.SpecJSON, record.CreatedAt.UTC().Format(time.RFC3339Nano), record.UpdatedAt.UTC().Format(time.RFC3339Nano), normalizeDefinitionWorkspace(record.WorkspaceID), normalizeDefinitionProject(record.ProjectID)})
	}
	return &scriptedWorkflowRows{columns: []string{"id", "name", "spec_json", "created_at", "updated_at", "workspace_id", "project_id"}, values: values}
}

func newScriptedWorkflowStore(t *testing.T, script *scriptedWorkflowDB) *SQLiteRunStore {
	t.Helper()
	name := fmt.Sprintf("workflow-definitions-scripted-%d", atomic.AddInt64(&scriptedWorkflowDriverCounter, 1))
	sql.Register(name, scriptedWorkflowDriver{script: script})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &SQLiteRunStore{db: db}
}

type workflowRepositoryStub struct {
	spec *workflow.WorkflowSpec
	path string
	err  error
}

func (s *workflowRepositoryStub) Load(context.Context, string) (*workflow.WorkflowSpec, string, error) {
	return s.spec, s.path, s.err
}

func TestWorkflowDefinitionServiceShouldReturnConfiguredPathsAndRepository(t *testing.T) {
	dir := shortTempDir(t)
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)

	if got, want := defaultWorkflowDefinitionRoot(), filepath.Join(home, ".agentflow", "workflows", "internal"); got != want {
		t.Fatalf("expected default root %q, got %q", want, got)
	}
	service := NewWorkflowDefinitionService(nil, "")
	if got, want := service.definitionPath("demo"), filepath.Join(home, ".agentflow", "workflows", "internal", "demo.json"); got != want {
		t.Fatalf("expected definition path %q, got %q", want, got)
	}
	if got := service.repository(); got == nil {
		t.Fatal("expected repository adapter to be returned")
	}
	if !isWorkflowPathRef(filepath.Join(dir, "demo.yaml")) || isWorkflowPathRef("demo.txt") {
		t.Fatal("expected workflow path detection to match only workflow files")
	}
	if got := NewWorkflowDefinitionService(nil, filepath.Join(dir, "custom")).rootDir; got != filepath.Join(dir, "custom") {
		t.Fatalf("expected explicit root to be preserved, got %q", got)
	}
}

func TestWorkflowDefinitionServiceShouldCreateLoadGetAndListDefinitions(t *testing.T) {
	dir := shortTempDir(t)
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := NewWorkflowDefinitionService(store, filepath.Join(home, ".agentflow", "workflows", "internal"))
	ctx := context.Background()

	created, err := service.Create(ctx, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "created", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}})
	if err != nil {
		t.Fatal(err)
	}
	if created.Inputs == nil || created.Outputs == nil || len(created.Inputs) != 0 || len(created.Outputs) != 0 {
		t.Fatalf("expected nil inputs/outputs to be normalized to empty maps, got %#v", created)
	}
	if _, err := os.Stat(service.definitionPath(created.ID)); err != nil {
		t.Fatalf("expected mirror file to exist: %v", err)
	}
	loadedByID, sourcePath, err := service.Load(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sourcePath != service.definitionPath(created.ID) || loadedByID.Name != created.Name {
		t.Fatalf("unexpected load result: path=%q spec=%#v", sourcePath, loadedByID)
	}
	loadedByName, _, err := service.Load(ctx, created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if loadedByName.Name != created.Name {
		t.Fatalf("expected fallback by name, got %#v", loadedByName)
	}
	got, err := service.Get(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID || got.Graph == "" || len(got.Order) != 1 {
		t.Fatalf("unexpected get result: %#v", got)
	}
	list, err := service.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("unexpected list result: %#v", list)
	}

	if _, _, err := prepareWorkflowDefinitionSpec(workflow.WorkflowSpec{Version: workflow.WorkflowVersion2, Name: "marshal", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}, Outputs: map[string]workflow.OutputSpec{"result": {Value: make(chan int)}}}); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("expected marshal failure for unsupported output value, got %v", err)
	}
	if _, err := workflowDefinitionFromSpec("broken", "broken", workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "broken", Nodes: []workflow.NodeSpec{{ID: "a", Kind: workflow.NodeKindNoop, DependsOn: []string{"missing"}}}}, time.Now(), time.Now()); err == nil {
		t.Fatal("expected workflow plan construction to fail for unknown dependency")
	}
	def, err := workflowDefinitionFromSpec("demo", "demo", workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "demo", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}, time.Unix(1, 0), time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	if def.Inputs == nil || def.Outputs == nil || len(def.Inputs) != 0 || len(def.Outputs) != 0 {
		t.Fatalf("expected empty maps for nil inputs and outputs, got %#v", def)
	}
	if _, err := service.definitionFromRecord(WorkflowDefinitionRecord{ID: "id", SpecJSON: `{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`, CreatedAt: time.Unix(3, 0), UpdatedAt: time.Unix(4, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.summaryFromRecord(WorkflowDefinitionRecord{ID: "id", SpecJSON: `{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`, CreatedAt: time.Unix(3, 0), UpdatedAt: time.Unix(4, 0)}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowDefinitionServiceShouldHandleLookupAndRecordErrors(t *testing.T) {
	dir := shortTempDir(t)
	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "agentflowd.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := NewWorkflowDefinitionService(store, filepath.Join(dir, "mirrors"))
	ctx := context.Background()
	record := WorkflowDefinitionRecord{ID: "demo-id", Name: "demo-name", SpecJSON: `{"version":"1","name":"demo-name","nodes":[{"id":"ok","kind":"noop"}]}`, CreatedAt: time.Unix(10, 0).UTC(), UpdatedAt: time.Unix(11, 0).UTC()}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, record.ID, record.Name, record.SpecJSON, record.CreatedAt.Format(time.RFC3339Nano), record.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if got, err := service.lookupRecord(ctx, record.ID); err != nil || got.ID != record.ID {
		t.Fatalf("expected direct lookup by id, got %#v, %v", got, err)
	}
	if got, err := service.lookupRecord(ctx, "  demo-name  "); err != nil || got.Name != record.Name {
		t.Fatalf("expected fallback lookup by name, got %#v, %v", got, err)
	}
	if _, err := service.lookupRecord(ctx, " "); err == nil || !strings.Contains(err.Error(), "ref is required") {
		t.Fatalf("expected blank ref validation error, got %v", err)
	}
	if _, err := service.definitionFromRecord(WorkflowDefinitionRecord{ID: "bad-json", SpecJSON: `{`}); err == nil || !strings.Contains(err.Error(), "unmarshal workflow definition") {
		t.Fatalf("expected malformed JSON error, got %v", err)
	}
	if _, err := service.summaryFromRecord(WorkflowDefinitionRecord{ID: "bad-json", SpecJSON: `{`}); err == nil || !strings.Contains(err.Error(), "unmarshal workflow definition") {
		t.Fatalf("expected malformed summary JSON error, got %v", err)
	}
	if _, err := service.getRecordByID(ctx, record.ID); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	if _, err := service.List(ctx); err == nil || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("expected closed-store list error, got %v", err)
	}
	if _, err := service.Get(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("expected closed-store get error, got %v", err)
	}
	if _, err := service.lookupRecord(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("expected closed-store lookup error, got %v", err)
	}
	var nilService *WorkflowDefinitionService
	if _, err := nilService.lookupRecord(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service lookup error, got %v", err)
	}
	if _, err := nilService.getRecordByID(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service get error, got %v", err)
	}
	if err := nilService.ensureMirror(WorkflowDefinition{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service mirror error, got %v", err)
	}
	if _, err := nilService.List(ctx); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service list error, got %v", err)
	}
	if _, err := nilService.Get(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service get error, got %v", err)
	}
	if _, err := nilService.Create(ctx, workflow.WorkflowSpec{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service create error, got %v", err)
	}
	if _, err := nilService.Update(ctx, record.ID, workflow.WorkflowSpec{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service update error, got %v", err)
	}
	if err := nilService.Delete(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service delete error, got %v", err)
	}
	if _, _, err := nilService.Load(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected nil service load error, got %v", err)
	}
	if _, err := service.Create(ctx, workflow.WorkflowSpec{Version: workflow.WorkflowVersion2, Name: "marshal", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}, Outputs: map[string]workflow.OutputSpec{"result": {Value: make(chan int)}}}); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("expected create marshalling failure, got %v", err)
	}
	updateStore, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "update-marshal.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = updateStore.Close() })
	if _, err := updateStore.db.ExecContext(ctx, `INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, record.ID, record.Name, record.SpecJSON, record.CreatedAt.Format(time.RFC3339Nano), record.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	updateService := NewWorkflowDefinitionService(updateStore, filepath.Join(dir, "update-marshal-mirrors"))
	if _, err := updateService.Update(ctx, record.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion2, Name: "marshal", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}, Outputs: map[string]workflow.OutputSpec{"result": {Value: make(chan int)}}}); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("expected update marshalling failure, got %v", err)
	}

	emptyStore, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "empty.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = emptyStore.Close() })
	emptyService := NewWorkflowDefinitionService(emptyStore, filepath.Join(dir, "empty-mirrors"))
	if _, err := emptyService.lookupRecord(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing lookup to return os.ErrNotExist, got %v", err)
	}
	if _, err := emptyService.getRecordByID(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing id lookup to return os.ErrNotExist, got %v", err)
	}
	if _, _, err := emptyService.Load(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing load to return os.ErrNotExist, got %v", err)
	}
	if _, err := emptyService.Get(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing get to return os.ErrNotExist, got %v", err)
	}
	if _, err := emptyService.Create(ctx, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "invalid"}); err == nil {
		t.Fatal("expected invalid create payload to fail")
	}
	if _, err := service.Update(ctx, record.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "invalid"}); err == nil {
		t.Fatal("expected invalid update payload to fail")
	}
	if err := emptyService.Delete(ctx, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing delete to return os.ErrNotExist, got %v", err)
	}

	badStore, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "bad.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = badStore.Close() })
	badRecord := WorkflowDefinitionRecord{ID: "bad-id", Name: "bad-name", SpecJSON: `{`, CreatedAt: time.Unix(12, 0).UTC(), UpdatedAt: time.Unix(13, 0).UTC()}
	if _, err := badStore.db.ExecContext(ctx, `INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, badRecord.ID, badRecord.Name, badRecord.SpecJSON, badRecord.CreatedAt.Format(time.RFC3339Nano), badRecord.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	badService := NewWorkflowDefinitionService(badStore, filepath.Join(dir, "bad-mirrors"))
	if _, _, err := badService.Load(ctx, badRecord.ID); err == nil || !strings.Contains(err.Error(), "unmarshal workflow definition") {
		t.Fatalf("expected load to fail for malformed record, got %v", err)
	}
	if _, err := badService.Get(ctx, badRecord.ID); err == nil || !strings.Contains(err.Error(), "unmarshal workflow definition") {
		t.Fatalf("expected get to fail for malformed record, got %v", err)
	}
	if _, err := badService.List(ctx); err == nil || !strings.Contains(err.Error(), "unmarshal workflow definition") {
		t.Fatalf("expected list to fail for malformed record, got %v", err)
	}
}

func TestWorkflowDefinitionServiceShouldMirrorAndWriteJSONAtomically(t *testing.T) {
	dir := shortTempDir(t)
	service := NewWorkflowDefinitionService(nil, filepath.Join(dir, "mirrors"))
	validSpec := workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "mirror", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}
	def, err := workflowDefinitionFromSpec("mirror-id", "mirror", validSpec, time.Unix(20, 0), time.Unix(21, 0))
	if err != nil {
		t.Fatal(err)
	}
	path := service.definitionPath(def.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(def.Spec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := service.ensureMirrorBytes(def.ID, data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := service.ensureMirrorBytes(def.ID, data); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(append(data, '\n')) {
		t.Fatalf("expected mirrored JSON to match, got %q, %v", string(got), err)
	}
	if err := service.ensureMirror(def); err != nil {
		t.Fatal(err)
	}
	if err := service.writeMirrorForRecord(WorkflowDefinitionRecord{ID: def.ID, SpecJSON: `{`}); err == nil {
		t.Fatal("expected malformed record JSON to fail")
	}
	if err := NewWorkflowDefinitionService(nil, "").ensureMirror(WorkflowDefinition{Spec: workflow.WorkflowSpec{Version: workflow.WorkflowVersion2, Name: "bad", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}, Outputs: map[string]workflow.OutputSpec{"result": {Value: make(chan int)}}}}); err == nil {
		t.Fatal("expected mirror marshalling to fail for unsupported values")
	}

	if err := writeJSONAtomicBytes(filepath.Join(dir, "atomic", "ok.json"), []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "atomic", "ok.json")); err != nil || string(got) != "{\"ok\":true}\n" {
		t.Fatalf("expected atomic write to persist JSON with newline, got %q, %v", string(got), err)
	}
	var originalLimit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &originalLimit); err != nil {
		t.Fatalf("getrlimit: %v", err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	var limitedErr error
	func() {
		defer func() {
			_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &originalLimit)
		}()
		limit := originalLimit
		limit.Cur = 0
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatalf("setrlimit: %v", err)
		}
		limitedErr = writeJSONAtomicBytes(filepath.Join(dir, "rlimit", "blocked.json"), []byte(`{"x":1}`))
	}()
	if limitedErr == nil || !strings.Contains(limitedErr.Error(), "file too large") {
		t.Fatalf("expected file-size-limited write to fail, got %v", limitedErr)
	}
	blockedDir := filepath.Join(dir, "blocked")
	if err := os.MkdirAll(blockedDir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomicBytes(filepath.Join(blockedDir, "nope.json"), []byte(`{"x":1}`)); err == nil {
		t.Fatal("expected create-temp failure in unwritable directory")
	}
	fileParent := filepath.Join(dir, "parent-file")
	if err := os.WriteFile(fileParent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomicBytes(filepath.Join(fileParent, "child.json"), []byte(`{"x":1}`)); err == nil {
		t.Fatal("expected mkdir failure when parent is a file")
	}
	dirTarget := filepath.Join(dir, "rename-target")
	if err := os.MkdirAll(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomicBytes(dirTarget, []byte(`{"x":1}`)); err == nil {
		t.Fatal("expected rename failure when destination already exists as a directory")
	}
	// The write/close failure branches in writeJSONAtomicBytes require an injected filesystem fault
	// that the standard library does not expose in this test environment.
}

func TestWorkflowDefinitionServiceShouldSurfaceMirrorRootErrors(t *testing.T) {
	dir := shortTempDir(t)
	rootFile := filepath.Join(dir, "mirror-root")
	if err := os.WriteFile(rootFile, []byte("not-a-directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := OpenSQLiteRunStore(context.Background(), filepath.Join(dir, "definitions.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	record := WorkflowDefinitionRecord{
		ID:        "definition-id",
		Name:      "definition-name",
		SpecJSON:  `{"version":"1","name":"definition-name","nodes":[{"id":"ok","kind":"noop"}]}`,
		CreatedAt: time.Unix(30, 0).UTC(),
		UpdatedAt: time.Unix(31, 0).UTC(),
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO workflow_definitions (id, name, spec_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, record.ID, record.Name, record.SpecJSON, record.CreatedAt.Format(time.RFC3339Nano), record.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}

	service := NewWorkflowDefinitionService(store, rootFile)

	if _, _, err := service.Load(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected load to fail when mirror root is a file, got %v", err)
	}
	if _, err := service.Get(ctx, record.ID); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected get to fail when mirror root is a file, got %v", err)
	}
	if _, err := service.Create(ctx, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "created", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected create to fail when mirror root is a file, got %v", err)
	}
	if _, err := service.Update(ctx, record.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "updated", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected update to fail when mirror root is a file, got %v", err)
	}
}

func TestWorkflowDefinitionServiceShouldTranslateDatabaseErrorsAndComposeRepositories(t *testing.T) {
	pathDir := shortTempDir(t)
	if translateWorkflowDefinitionDBError(nil) != nil {
		t.Fatal("expected nil database error to stay nil")
	}
	if got := translateWorkflowDefinitionDBError(errors.New("UNIQUE constraint failed: workflow_definitions.name")); !errors.Is(got, ErrWorkflowDefinitionConflict) {
		t.Fatalf("expected unique constraint to translate to conflict, got %v", got)
	}
	if got := translateWorkflowDefinitionDBError(errors.New("boom")); got == nil || got.Error() != "boom" {
		t.Fatalf("expected non-unique errors to pass through, got %v", got)
	}
	if !isSQLiteUniqueConstraint(errors.New("constraint failed: workflow_definitions.name")) || isSQLiteUniqueConstraint(errors.New("boom")) {
		t.Fatal("expected SQLite constraint detection to match only constraint failures")
	}

	internal := &workflowRepositoryStub{spec: &workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "internal", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}, path: "/internal"}
	external := &workflowRepositoryStub{spec: &workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "external", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}, path: "/external"}
	if got := newCompositeWorkflowRepository(nil, external); got != external {
		t.Fatal("expected nil internal repository to return external repository")
	}
	if got := newCompositeWorkflowRepository(internal, nil); got != internal {
		t.Fatal("expected nil external repository to return internal repository")
	}
	composite, ok := newCompositeWorkflowRepository(internal, external).(compositeWorkflowRepository)
	if !ok {
		t.Fatal("expected both repositories to produce a composite repository")
	}
	if spec, path, err := composite.Load(context.Background(), filepath.Join(pathDir, "workflow.yaml")); err != nil || spec.Name != "external" || path != "/external" {
		t.Fatalf("expected workflow-path refs to use external repository, got %#v, %q, %v", spec, path, err)
	}
	if spec, path, err := composite.Load(context.Background(), "internal"); err != nil || spec.Name != "internal" || path != "/internal" {
		t.Fatalf("expected internal repository to win when it succeeds, got %#v, %q, %v", spec, path, err)
	}
	fallback := compositeWorkflowRepository{internal: &workflowRepositoryStub{err: os.ErrNotExist}, external: external}
	if spec, path, err := fallback.Load(context.Background(), "missing"); err != nil || spec.Name != "external" || path != "/external" {
		t.Fatalf("expected not-exist lookups to fall back to external repository, got %#v, %q, %v", spec, path, err)
	}
	boom := errors.New("lookup failed")
	failing := compositeWorkflowRepository{internal: &workflowRepositoryStub{err: boom}, external: external}
	if _, _, err := failing.Load(context.Background(), "missing"); !errors.Is(err, boom) {
		t.Fatalf("expected internal lookup errors to pass through, got %v", err)
	}
}

func TestWorkflowDefinitionServiceShouldHandleTransactionFailures(t *testing.T) {
	dir := shortTempDir(t)
	createdAt := time.Unix(100, 0).UTC()
	updatedAt := time.Unix(101, 0).UTC()
	current := WorkflowDefinitionRecord{ID: "current-id", Name: "current-name", SpecJSON: `{"version":"1","name":"current-name","nodes":[{"id":"ok","kind":"noop"}]}`, CreatedAt: createdAt, UpdatedAt: updatedAt}
	validSpec := workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "current-name", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}
	prepareMirror := func(root string) (*WorkflowDefinitionService, string) {
		service := NewWorkflowDefinitionService(nil, root)
		path := service.definitionPath(current.ID)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		def, err := workflowDefinitionFromSpec(current.ID, current.Name, validSpec, createdAt, updatedAt)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(def.Spec, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return service, path
	}

	t.Run("create should remove mirror when commit fails", func(t *testing.T) {
		service := NewWorkflowDefinitionService(newScriptedWorkflowStore(t, &scriptedWorkflowDB{commitErr: errors.New("commit failed")}), filepath.Join(dir, "create-mirror"))
		_, err := service.Create(context.Background(), validSpec)
		if err == nil || !strings.Contains(err.Error(), "commit failed") {
			t.Fatalf("expected create commit failure, got %v", err)
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "create-mirror"))
		if len(entries) != 0 {
			t.Fatalf("expected create rollback to remove mirror file, found %d entries", len(entries))
		}
	})

	t.Run("create should translate unique constraint failures", func(t *testing.T) {
		service := NewWorkflowDefinitionService(newScriptedWorkflowStore(t, &scriptedWorkflowDB{execErr: errors.New("UNIQUE constraint failed: workflow_definitions.name")}), filepath.Join(dir, "create-conflict"))
		_, err := service.Create(context.Background(), validSpec)
		if !errors.Is(err, ErrWorkflowDefinitionConflict) {
			t.Fatalf("expected conflict error, got %v", err)
		}
	})

	t.Run("create should fail before mirror creation when begin tx fails", func(t *testing.T) {
		service := NewWorkflowDefinitionService(newScriptedWorkflowStore(t, &scriptedWorkflowDB{beginErr: errors.New("begin failed")}), filepath.Join(dir, "create-begin"))
		if _, err := service.Create(context.Background(), validSpec); err == nil || !strings.Contains(err.Error(), "begin failed") {
			t.Fatalf("expected begin error, got %v", err)
		}
	})

	t.Run("update should restore mirror when commit fails", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, execErr: nil, commitErr: errors.New("commit failed")})
		service, path := prepareMirror(filepath.Join(dir, "update-restore"))
		service.store = store
		if _, err := service.Update(context.Background(), current.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "updated", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "commit failed") {
			t.Fatalf("expected update commit failure, got %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "current-name") {
			t.Fatalf("expected original mirror contents to be restored, got %s", string(got))
		}
	})

	t.Run("update should surface restore failures", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: {ID: current.ID, Name: current.Name, SpecJSON: `{`, CreatedAt: createdAt, UpdatedAt: updatedAt}}, commitErr: errors.New("commit failed")})
		service := NewWorkflowDefinitionService(store, filepath.Join(dir, "update-restore-fail"))
		if _, err := service.Update(context.Background(), current.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "updated", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "restore mirror") {
			t.Fatalf("expected wrapped restore error, got %v", err)
		}
	})

	t.Run("update should fail before mirror creation when exec fails", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, execErr: errors.New("update failed")})
		service := NewWorkflowDefinitionService(store, filepath.Join(dir, "update-exec"))
		if _, err := service.Update(context.Background(), current.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "updated", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "update failed") {
			t.Fatalf("expected update exec failure, got %v", err)
		}
	})

	t.Run("delete should restore mirror when commit fails", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, commitErr: errors.New("commit failed")})
		service, path := prepareMirror(filepath.Join(dir, "delete-restore"))
		service.store = store
		if err := service.Delete(context.Background(), current.ID); err == nil || !strings.Contains(err.Error(), "commit failed") {
			t.Fatalf("expected delete commit failure, got %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "current-name") {
			t.Fatalf("expected delete to restore the original mirror, got %s", string(got))
		}
	})

	t.Run("delete should surface restore failures", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: {ID: current.ID, Name: current.Name, SpecJSON: `{`, CreatedAt: createdAt, UpdatedAt: updatedAt}}, commitErr: errors.New("commit failed")})
		service, path := prepareMirror(filepath.Join(dir, "delete-restore-fail"))
		service.store = store
		if err := service.Delete(context.Background(), current.ID); err == nil || !strings.Contains(err.Error(), "restore mirror") {
			t.Fatalf("expected wrapped delete restore error, got %v", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected delete rollback mirror file to be gone, got %v", err)
		}
	})

	t.Run("delete should fail before mirror removal when exec fails", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, execErr: errors.New("delete failed")})
		service := NewWorkflowDefinitionService(store, filepath.Join(dir, "delete-exec"))
		if err := service.Delete(context.Background(), current.ID); err == nil || !strings.Contains(err.Error(), "delete failed") {
			t.Fatalf("expected delete exec failure, got %v", err)
		}
	})

	t.Run("delete should surface mirror removal errors", func(t *testing.T) {
		store := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}})
		service := NewWorkflowDefinitionService(store, filepath.Join(dir, "delete-remove-error"))
		path := service.definitionPath(current.ID)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "busy.txt"), []byte("busy"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := service.Delete(context.Background(), current.ID); err == nil || !strings.Contains(err.Error(), "not a directory") && !strings.Contains(err.Error(), "directory not empty") {
			t.Fatalf("expected remove error, got %v", err)
		}
	})

	t.Run("begin tx failures should surface for update and delete", func(t *testing.T) {
		updateStore := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, beginErr: errors.New("begin failed")})
		updateService := NewWorkflowDefinitionService(updateStore, filepath.Join(dir, "update-begin"))
		if _, err := updateService.Update(context.Background(), current.ID, workflow.WorkflowSpec{Version: workflow.WorkflowVersion1, Name: "updated", Nodes: []workflow.NodeSpec{{ID: "ok", Kind: workflow.NodeKindNoop}}}); err == nil || !strings.Contains(err.Error(), "begin failed") {
			t.Fatalf("expected update begin failure, got %v", err)
		}
		deleteStore := newScriptedWorkflowStore(t, &scriptedWorkflowDB{lookupByID: map[string]WorkflowDefinitionRecord{current.ID: current}, beginErr: errors.New("begin failed")})
		deleteService := NewWorkflowDefinitionService(deleteStore, filepath.Join(dir, "delete-begin"))
		if err := deleteService.Delete(context.Background(), current.ID); err == nil || !strings.Contains(err.Error(), "begin failed") {
			t.Fatalf("expected delete begin failure, got %v", err)
		}
	})
}
