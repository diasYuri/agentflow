package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thejerf/suture/v4"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

func TestServerShouldServeAndStopWhenContextIsCancelled(t *testing.T) {
	dir := shortTempDir(t)
	cfg := Config{
		SocketPath: filepath.Join(dir, "agentflowd.sock"),
		PIDPath:    filepath.Join(dir, "agentflowd.pid"),
		LogPath:    filepath.Join(dir, "agentflowd.log"),
		RunRoot:    filepath.Join(dir, "runs"),
	}
	server := NewServer(cfg, NewManager(cfg, nil, nil), time.Unix(1700000000, 0).UTC(), func() {}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := server.Serve(ctx); !errors.Is(err, suture.ErrDoNotRestart) {
		t.Fatalf("expected non-restart sentinel on cancelled context, got %v", err)
	}
	if _, err := os.Stat(cfg.SocketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected socket file cleanup, got %v", err)
	}
}

func TestServerShouldReturnErrorWhenSocketParentIsAFile(t *testing.T) {
	dir := shortTempDir(t)
	blockedParent := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blockedParent, []byte("blocked"), 0o644); err != nil {
		t.Fatal(err)
	}
	blockedSocketDir := filepath.Join(blockedParent, "nested")
	cfg := Config{
		SocketPath: filepath.Join(blockedSocketDir, "agentflowd.sock"),
		PIDPath:    filepath.Join(dir, "agentflowd.pid"),
		LogPath:    filepath.Join(dir, "agentflowd.log"),
		RunRoot:    filepath.Join(dir, "runs"),
	}
	server := NewServer(cfg, NewManager(cfg, nil, nil), time.Unix(1700000000, 0).UTC(), func() {}, nil)
	if err := server.Serve(context.Background()); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected mkdir error for socket parent, got %v", err)
	}
}

// The remaining Serve() branches depend on OS-level chmod failures or a
// non-ErrServerClosed return from http.Server after shutdown. This sandbox
// also blocks unix socket bind attempts, so the Serve happy path cannot be
// exercised deterministically without changing production code.
func TestServerShouldReturnErrorWhenSocketPathIsTooLong(t *testing.T) {
	dir := shortTempDir(t)
	longName := strings.Repeat("a", 200)
	cfg := Config{
		SocketPath: filepath.Join(dir, longName, longName, longName, "agentflowd.sock"),
		PIDPath:    filepath.Join(dir, "agentflowd.pid"),
		LogPath:    filepath.Join(dir, "agentflowd.log"),
		RunRoot:    filepath.Join(dir, "runs"),
	}
	server := NewServer(cfg, NewManager(cfg, nil, nil), time.Unix(1700000000, 0).UTC(), func() {}, nil)
	if err := server.Serve(context.Background()); err == nil || !strings.Contains(strings.ToLower(err.Error()), "bind") {
		t.Fatalf("expected listen error for overly long socket path, got %v", err)
	}
}

func TestServerShouldExposeUtilityHelpers(t *testing.T) {
	server := NewServer(Config{SocketPath: "/tmp/agentflowd.sock"}, nil, time.Unix(1700000000, 0).UTC(), nil, nil)
	if got := server.String(); got != "agentflowd-rpc(/tmp/agentflowd.sock)" {
		t.Fatalf("expected stringer output, got %q", got)
	}
	if server.logger == nil {
		t.Fatal("expected nil logger to be replaced with slog default")
	}

	if got := parentDir("/tmp/agentflowd.sock"); got != "/tmp" {
		t.Fatalf("expected parent dir /tmp, got %q", got)
	}
	if got := parentDir("agentflowd.sock"); got != "." {
		t.Fatalf("expected current directory fallback, got %q", got)
	}

	rr := httptest.NewRecorder()
	writeJSON(rr, http.StatusCreated, map[string]string{"ok": "yes"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", rr.Code)
	}
	if got := rr.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("expected JSON content type, got %q", got)
	}
	var payload map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode JSON response: %v", err)
	}
	if payload["ok"] != "yes" {
		t.Fatalf("expected encoded payload, got %#v", payload)
	}

	errRR := httptest.NewRecorder()
	writeError(errRR, http.StatusBadRequest, "bad request")
	if err := json.Unmarshal(errRR.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if payload["error"] != "bad request" {
		t.Fatalf("expected error payload, got %#v", payload)
	}

	specJSON := `{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}]}`
	spec, err := decodeWorkflowSpecRequest(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(specJSON)))
	if err != nil {
		t.Fatalf("expected valid workflow spec, got %v", err)
	}
	if spec.Name != "demo" || len(spec.Nodes) != 1 {
		t.Fatalf("unexpected decoded spec: %#v", spec)
	}

	unknownFieldReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"version":"1","name":"demo","nodes":[{"id":"ok","kind":"noop"}],"unexpected":true}`))
	if _, err := decodeWorkflowSpecRequest(unknownFieldReq); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}

	workflowDefCases := []struct {
		name string
		err  error
		want int
	}{
		{name: "missing", err: os.ErrNotExist, want: http.StatusNotFound},
		{name: "conflict", err: ErrWorkflowDefinitionConflict, want: http.StatusConflict},
		{name: "invalid", err: ErrWorkflowDefinitionInvalid, want: http.StatusBadRequest},
		{name: "not configured", err: errors.New("workflow definitions are not configured"), want: http.StatusServiceUnavailable},
		{name: "default", err: errors.New("boom"), want: http.StatusInternalServerError},
	}
	for _, tc := range workflowDefCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusForWorkflowDefinitionError(tc.err); got != tc.want {
				t.Fatalf("expected %d, got %d", tc.want, got)
			}
		})
	}

	errorCases := []struct {
		name string
		err  error
		want int
	}{
		{name: "missing", err: os.ErrNotExist, want: http.StatusNotFound},
		{name: "resume", err: errors.New("workflow run \"run-1\" is success; only paused runs can be resumed"), want: http.StatusConflict},
		{name: "approve", err: errors.New("workflow run \"run-1\" is running; only wait_approval runs can be approved"), want: http.StatusConflict},
		{name: "reject", err: errors.New("workflow run \"run-1\" is running; only wait_approval runs can be rejected"), want: http.StatusConflict},
		{name: "inactive", err: errors.New("workflow run \"run-1\" is not active in this daemon process"), want: http.StatusConflict},
		{name: "persisted request", err: errors.New("workflow run \"run-1\" has no persisted request; cannot resume"), want: http.StatusConflict},
		{name: "already success", err: errors.New("workflow run \"run-1\" is already success"), want: http.StatusConflict},
		{name: "already failed", err: errors.New("workflow run \"run-1\" is already failed"), want: http.StatusConflict},
		{name: "already cancelled", err: errors.New("workflow run \"run-1\" is already cancelled"), want: http.StatusConflict},
		{name: "default", err: errors.New("boom"), want: http.StatusInternalServerError},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusForError(tc.err); got != tc.want {
				t.Fatalf("expected %d, got %d", tc.want, got)
			}
		})
	}
}

func TestServerShouldHandleAdministrativeAndWorkflowCollectionRoutes(t *testing.T) {
	server, manager, dir := newServerRouteFixture(t)
	_ = dir
	startRun := startDemoWorkflowRun(t, manager, dir)
	server = NewServer(server.cfg, manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)

	statusRR := serveJSONRequest(t, server, http.MethodGet, "/v1/daemon/status", nil)
	if statusRR.Code != http.StatusOK {
		t.Fatalf("expected daemon status 200, got %d: %s", statusRR.Code, statusRR.Body.String())
	}
	var status DaemonStatus
	decodeRecorderBody(t, statusRR, &status)
	if status.Socket != server.cfg.SocketPath || status.Runs == 0 {
		t.Fatalf("unexpected daemon status: %#v", status)
	}

	if got := serveJSONRequest(t, server, http.MethodPost, "/v1/daemon/status", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected method not allowed, got %d", got.Code)
	}

	stopped := false
	server.stop = func() { stopped = true }
	stopRR := serveJSONRequest(t, server, http.MethodPost, "/v1/daemon/stop", nil)
	if stopRR.Code != http.StatusOK {
		t.Fatalf("expected stop 200, got %d: %s", stopRR.Code, stopRR.Body.String())
	}
	if !stopped {
		t.Fatal("expected stop callback to be invoked")
	}
	if got := serveJSONRequest(t, server, http.MethodGet, "/v1/daemon/stop", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected method not allowed, got %d", got.Code)
	}

	listRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows", nil)
	if listRR.Code != http.StatusOK {
		t.Fatalf("expected workflow list 200, got %d: %s", listRR.Code, listRR.Body.String())
	}
	var list ListWorkflowsResponse
	decodeRecorderBody(t, listRR, &list)
	if len(list.Runs) == 0 || list.Runs[0].ID != startRun.ID {
		t.Fatalf("expected workflow list to include started run, got %#v", list)
	}

	decodeErrRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows", strings.NewReader(`{"workflow_ref":"demo",`))
	if decodeErrRR.Code != http.StatusBadRequest {
		t.Fatalf("expected decode error to return 400, got %d", decodeErrRR.Code)
	}

	missingRefRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows", strings.NewReader(`{"workflow_ref":""}`))
	if missingRefRR.Code != http.StatusBadRequest {
		t.Fatalf("expected missing workflow ref to return 400, got %d", missingRefRR.Code)
	}

	runRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows", strings.NewReader(`{"workflow_ref":"demo","working_dir":"`+dir+`"}`))
	if runRR.Code != http.StatusAccepted {
		t.Fatalf("expected workflow run 202, got %d: %s", runRR.Code, runRR.Body.String())
	}
	var runResp RunWorkflowResponse
	decodeRecorderBody(t, runRR, &runResp)
	if runResp.Run.ID == "" {
		t.Fatal("expected a generated run id")
	}

	if got := serveJSONRequest(t, server, http.MethodPut, "/v1/workflows", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected method not allowed, got %d", got.Code)
	}
}

func TestServerShouldReturnServiceUnavailableWhenWorkflowDefinitionsAreDisabled(t *testing.T) {
	dir := shortTempDir(t)
	cfg := Config{
		SocketPath: filepath.Join(dir, "agentflowd.sock"),
		PIDPath:    filepath.Join(dir, "agentflowd.pid"),
		LogPath:    filepath.Join(dir, "agentflowd.log"),
		RunRoot:    filepath.Join(dir, "runs"),
	}
	server := NewServer(cfg, NewManager(cfg, nil, nil), time.Unix(1700000000, 0).UTC(), func() {}, nil)
	rr := serveJSONRequest(t, server, http.MethodGet, "/v1/workflow-definitions", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected workflow definitions disabled to return 503, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestServerShouldHandleWorkflowDefinitionRoutes(t *testing.T) {
	server, _, dir := newServerRouteFixture(t)
	server = NewServer(server.cfg, server.manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)

	if got := serveJSONRequest(t, server, http.MethodGet, "/v1/workflow-definitions/missing", nil); got.Code != http.StatusNotFound {
		t.Fatalf("expected missing workflow definition 404, got %d", got.Code)
	}
	if got := serveJSONRequest(t, server, http.MethodDelete, "/v1/workflow-definitions/missing", nil); got.Code != http.StatusNotFound {
		t.Fatalf("expected missing workflow definition delete 404, got %d", got.Code)
	}

	listRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflow-definitions", nil)
	if listRR.Code != http.StatusOK {
		t.Fatalf("expected workflow definition list 200, got %d: %s", listRR.Code, listRR.Body.String())
	}
	var list WorkflowDefinitionsResponse
	decodeRecorderBody(t, listRR, &list)
	if len(list.Definitions) != 0 {
		t.Fatalf("expected empty definition list, got %#v", list)
	}

	if got := serveJSONRequest(t, server, http.MethodPost, "/v1/workflow-definitions", strings.NewReader(`{"version":"1","name":"demo",`)); got.Code != http.StatusBadRequest {
		t.Fatalf("expected malformed payload to return 400, got %d", got.Code)
	}
	if got := serveJSONRequest(t, server, http.MethodPut, "/v1/workflow-definitions", nil); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected method not allowed, got %d", got.Code)
	}
	if got := serveJSONRequest(t, server, http.MethodPost, "/v1/workflow-definitions", strings.NewReader(`{"version":"1","name":"bad","nodes":[]}`)); got.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid workflow definition to return 400, got %d", got.Code)
	}

	specBody := `{"version":"1","name":"route-definition","nodes":[{"id":"ok","kind":"noop"}]}`
	createRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflow-definitions", strings.NewReader(specBody))
	if createRR.Code != http.StatusCreated {
		t.Fatalf("expected workflow definition creation 201, got %d: %s", createRR.Code, createRR.Body.String())
	}
	if location := createRR.Header().Get("Location"); !strings.HasPrefix(location, "/v1/workflow-definitions/") {
		t.Fatalf("expected location header, got %q", location)
	}
	var createResp WorkflowDefinitionResponse
	decodeRecorderBody(t, createRR, &createResp)
	if createResp.WorkflowDefinition.ID == "" {
		t.Fatal("expected generated workflow definition id")
	}

	getPath := "/v1/workflow-definitions/" + createResp.WorkflowDefinition.ID
	getRR := serveJSONRequest(t, server, http.MethodGet, getPath, nil)
	if getRR.Code != http.StatusOK {
		t.Fatalf("expected workflow definition get 200, got %d: %s", getRR.Code, getRR.Body.String())
	}

	updateBody := `{"version":"1","name":"route-definition-updated","nodes":[{"id":"ok","kind":"noop"}],"description":"updated"}`
	updateRR := serveJSONRequest(t, server, http.MethodPut, getPath, strings.NewReader(updateBody))
	if updateRR.Code != http.StatusOK {
		t.Fatalf("expected workflow definition update 200, got %d: %s", updateRR.Code, updateRR.Body.String())
	}
	var updateResp WorkflowDefinitionResponse
	decodeRecorderBody(t, updateRR, &updateResp)
	if updateResp.WorkflowDefinition.Spec.Name != "route-definition-updated" {
		t.Fatalf("expected updated name, got %#v", updateResp.WorkflowDefinition.Spec)
	}
	if got := serveJSONRequest(t, server, http.MethodPut, getPath, strings.NewReader(`{"version":"1","name":"broken",`)); got.Code != http.StatusBadRequest {
		t.Fatalf("expected malformed workflow definition update to return 400, got %d", got.Code)
	}
	if got := serveJSONRequest(t, server, http.MethodPut, getPath, strings.NewReader(`{"version":"1","name":"bad","nodes":[]}`)); got.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid workflow definition update to return 400, got %d", got.Code)
	}

	deleteRR := serveJSONRequest(t, server, http.MethodDelete, getPath, nil)
	if deleteRR.Code != http.StatusNoContent {
		t.Fatalf("expected delete 204, got %d: %s", deleteRR.Code, deleteRR.Body.String())
	}

	missingRR := serveJSONRequest(t, server, http.MethodGet, getPath, nil)
	if missingRR.Code != http.StatusNotFound {
		t.Fatalf("expected missing definition 404, got %d: %s", missingRR.Code, missingRR.Body.String())
	}

	emptyIDRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflow-definitions/", nil)
	if emptyIDRR.Code != http.StatusNotFound {
		t.Fatalf("expected empty id 404, got %d: %s", emptyIDRR.Code, emptyIDRR.Body.String())
	}

	if got := serveJSONRequest(t, server, http.MethodPost, getPath, strings.NewReader(specBody)); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected method not allowed, got %d", got.Code)
	}

	_ = dir
}

func TestServerWorkflowDefinitionRoutesScopeProject(t *testing.T) {
	server, _, _ := newServerRouteFixture(t)
	workspaceID := "4ad5e6ac-9b1c-46fc-971c-ad17abdc7d73"
	projectID := "a154fa55-d68f-44f9-9497-c3111640a18f"
	path := "/v1/workflow-definitions?workspace_id=" + workspaceID + "&project_id=" + projectID
	spec := `{"version":"1","name":"deploy","nodes":[{"id":"ok","kind":"noop"}]}`
	created := serveJSONRequest(t, server, http.MethodPost, path, strings.NewReader(spec))
	if created.Code != http.StatusCreated {
		t.Fatalf("expected scoped definition create, got %d: %s", created.Code, created.Body.String())
	}
	var body WorkflowDefinitionResponse
	decodeRecorderBody(t, created, &body)
	if body.WorkflowDefinition.WorkspaceID != workspaceID || body.WorkflowDefinition.ProjectID != projectID {
		t.Fatalf("unexpected definition owner: %#v", body.WorkflowDefinition)
	}
	location := created.Header().Get("Location")
	if !strings.Contains(location, "workspace_id="+workspaceID) || !strings.Contains(location, "project_id="+projectID) {
		t.Fatalf("expected scoped location header, got %q", location)
	}
	if got := serveJSONRequest(t, server, http.MethodGet, location, nil); got.Code != http.StatusOK {
		t.Fatalf("expected location to resolve scoped definition, got %d: %s", got.Code, got.Body.String())
	}
	if got := serveJSONRequest(t, server, http.MethodGet, "/v1/workflow-definitions/"+body.WorkflowDefinition.ID, nil); got.Code != http.StatusNotFound {
		t.Fatalf("expected unscoped lookup to hide project definition, got %d", got.Code)
	}
	if got := serveJSONRequest(t, server, http.MethodGet, path, nil); got.Code != http.StatusOK {
		t.Fatalf("expected scoped list, got %d: %s", got.Code, got.Body.String())
	}
}

func TestServerShouldHandleWorkflowInstanceRoutes(t *testing.T) {
	server, manager, dir := newServerRouteFixture(t)
	server = NewServer(server.cfg, manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)

	detailRun := addDetailedWorkflowRun(t, manager, dir, "detail-run")

	missingRootRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/", nil)
	if missingRootRR.Code != http.StatusNotFound {
		t.Fatalf("expected missing root route 404, got %d", missingRootRR.Code)
	}

	statusRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID, nil)
	if statusRR.Code != http.StatusOK {
		t.Fatalf("expected workflow status 200, got %d: %s", statusRR.Code, statusRR.Body.String())
	}
	var statusResp RunWorkflowResponse
	decodeRecorderBody(t, statusRR, &statusResp)
	if statusResp.Run.ID != detailRun.ID {
		t.Fatalf("expected run id %q, got %q", detailRun.ID, statusResp.Run.ID)
	}

	missingStatusRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/missing-run", nil)
	if missingStatusRR.Code != http.StatusNotFound {
		t.Fatalf("expected missing workflow status 404, got %d", missingStatusRR.Code)
	}

	logsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/logs", nil)
	if logsRR.Code != http.StatusOK {
		t.Fatalf("expected logs 200, got %d: %s", logsRR.Code, logsRR.Body.String())
	}
	var logsResp LogsResponse
	decodeRecorderBody(t, logsRR, &logsResp)
	if len(logsResp.Lines) != 2 {
		t.Fatalf("expected two log lines, got %#v", logsResp)
	}

	missingLogsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/missing-run/logs", nil)
	if missingLogsRR.Code != http.StatusNotFound {
		t.Fatalf("expected missing logs 404, got %d", missingLogsRR.Code)
	}

	eventsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/events?cursor=-5&limit=5001", nil)
	if eventsRR.Code != http.StatusOK {
		t.Fatalf("expected events 200, got %d: %s", eventsRR.Code, eventsRR.Body.String())
	}
	var eventsResp WorkflowEventsResponse
	decodeRecorderBody(t, eventsRR, &eventsResp)
	if len(eventsResp.Events) == 0 || eventsResp.NextCursor == 0 {
		t.Fatalf("expected paginated events response, got %#v", eventsResp)
	}

	missingEventsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/missing-run/events", nil)
	if missingEventsRR.Code != http.StatusNotFound {
		t.Fatalf("expected missing events 404, got %d", missingEventsRR.Code)
	}

	missingRouteCases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/workflows/missing-run/cancel"},
		{http.MethodPost, "/v1/workflows/missing-run/pause"},
		{http.MethodPost, "/v1/workflows/missing-run/resume"},
		{http.MethodPost, "/v1/workflows/missing-run/approve"},
		{http.MethodPost, "/v1/workflows/missing-run/reject"},
		{http.MethodGet, "/v1/workflows/missing-run/artifacts"},
		{http.MethodGet, "/v1/workflows/missing-run/artifact-path?artifact_id=text"},
		{http.MethodGet, "/v1/workflows/missing-run/artifacts/text"},
		{http.MethodGet, "/v1/workflows/missing-run/nodes"},
		{http.MethodGet, "/v1/workflows/missing-run/nodes/alpha"},
		{http.MethodGet, "/v1/workflows/missing-run/plan"},
		{http.MethodGet, "/v1/workflows/missing-run/summary"},
		{http.MethodGet, "/v1/workflows/missing-run/timeline"},
		{http.MethodGet, "/v1/workflows/missing-run/inspect"},
	}
	for _, tc := range missingRouteCases {
		t.Run(tc.path, func(t *testing.T) {
			if got := serveJSONRequest(t, server, tc.method, tc.path, nil); got.Code != http.StatusNotFound {
				t.Fatalf("expected missing route 404, got %d", got.Code)
			}
		})
	}

	cancelRun := addRunningWorkflowRun(t, manager, dir, "cancel-run")
	cancelRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+cancelRun.ID+"/cancel", nil)
	if cancelRR.Code != http.StatusOK {
		t.Fatalf("expected cancel 200, got %d: %s", cancelRR.Code, cancelRR.Body.String())
	}

	pauseRun := addRunningWorkflowRun(t, manager, dir, "pause-run")
	pauseRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+pauseRun.ID+"/pause", nil)
	if pauseRR.Code != http.StatusOK {
		t.Fatalf("expected pause 200, got %d: %s", pauseRR.Code, pauseRR.Body.String())
	}

	resumeRun := addPausedWorkflowRun(t, manager, dir, "resume-run")
	resumeRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+resumeRun.ID+"/resume", nil)
	if resumeRR.Code != http.StatusOK {
		t.Fatalf("expected resume 200, got %d: %s", resumeRR.Code, resumeRR.Body.String())
	}

	approvalRun := addWaitingApprovalRun(t, manager, dir, "approve-run", "review me")
	approveRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+approvalRun.ID+"/approve", nil)
	if approveRR.Code != http.StatusOK {
		t.Fatalf("expected approve 200, got %d: %s", approveRR.Code, approveRR.Body.String())
	}

	rejectRun := addWaitingApprovalRun(t, manager, dir, "reject-run", "review me")
	rejectRR := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+rejectRun.ID+"/reject?reason=not+good", nil)
	if rejectRR.Code != http.StatusOK {
		t.Fatalf("expected reject 200, got %d: %s", rejectRR.Code, rejectRR.Body.String())
	}

	artifactsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/artifacts", nil)
	if artifactsRR.Code != http.StatusOK {
		t.Fatalf("expected artifacts 200, got %d: %s", artifactsRR.Code, artifactsRR.Body.String())
	}
	var artifactsResp WorkflowArtifactsResponse
	decodeRecorderBody(t, artifactsRR, &artifactsResp)
	if len(artifactsResp.Artifacts) != 2 {
		t.Fatalf("expected two artifacts, got %#v", artifactsResp)
	}

	artifactPathRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/artifact-path", nil)
	if artifactPathRR.Code != http.StatusBadRequest {
		t.Fatalf("expected missing artifact_id 400, got %d", artifactPathRR.Code)
	}

	artifactPathOKRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/artifact-path?artifact_id=text", nil)
	if artifactPathOKRR.Code != http.StatusOK {
		t.Fatalf("expected artifact path 200, got %d: %s", artifactPathOKRR.Code, artifactPathOKRR.Body.String())
	}

	artifactShowRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/artifacts/text", nil)
	if artifactShowRR.Code != http.StatusOK {
		t.Fatalf("expected artifact show 200, got %d: %s", artifactShowRR.Code, artifactShowRR.Body.String())
	}
	var artifactResp WorkflowArtifactResponse
	decodeRecorderBody(t, artifactShowRR, &artifactResp)
	if artifactResp.ID != "text" || !artifactResp.IsText {
		t.Fatalf("expected inline text artifact, got %#v", artifactResp)
	}

	nodesRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/nodes", nil)
	if nodesRR.Code != http.StatusOK {
		t.Fatalf("expected nodes 200, got %d: %s", nodesRR.Code, nodesRR.Body.String())
	}
	var nodesResp WorkflowNodesResponse
	decodeRecorderBody(t, nodesRR, &nodesResp)
	if len(nodesResp.Nodes) != 3 {
		t.Fatalf("expected three node results, got %#v", nodesResp)
	}

	nodeRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/nodes/alpha", nil)
	if nodeRR.Code != http.StatusOK {
		t.Fatalf("expected node 200, got %d: %s", nodeRR.Code, nodeRR.Body.String())
	}
	var nodeResp WorkflowNodeResponse
	decodeRecorderBody(t, nodeRR, &nodeResp)
	if len(nodeResp.Instances) != 2 {
		t.Fatalf("expected two alpha instances, got %#v", nodeResp)
	}

	planRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/plan", nil)
	if planRR.Code != http.StatusOK {
		t.Fatalf("expected plan 200, got %d: %s", planRR.Code, planRR.Body.String())
	}
	var planResp WorkflowPlanResponse
	decodeRecorderBody(t, planRR, &planResp)
	if planResp.RunID != detailRun.ID || planResp.Plan["order"] == nil {
		t.Fatalf("expected workflow plan payload, got %#v", planResp)
	}

	summaryRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/summary", nil)
	if summaryRR.Code != http.StatusOK {
		t.Fatalf("expected summary 200, got %d: %s", summaryRR.Code, summaryRR.Body.String())
	}
	var summaryResp WorkflowSummaryResponse
	decodeRecorderBody(t, summaryRR, &summaryResp)
	if summaryResp.Summary.Workflow != "demo" || len(summaryResp.Summary.Timeline) != 2 {
		t.Fatalf("expected summary payload, got %#v", summaryResp)
	}

	timelineRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/timeline?cursor=-2&limit=1", nil)
	if timelineRR.Code != http.StatusOK {
		t.Fatalf("expected timeline 200, got %d: %s", timelineRR.Code, timelineRR.Body.String())
	}
	var timelineResp WorkflowTimelineResponse
	decodeRecorderBody(t, timelineRR, &timelineResp)
	if len(timelineResp.Entries) != 1 || !timelineResp.HasMore {
		t.Fatalf("expected paginated timeline, got %#v", timelineResp)
	}

	inspectRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/inspect", nil)
	if inspectRR.Code != http.StatusOK {
		t.Fatalf("expected inspect 200, got %d: %s", inspectRR.Code, inspectRR.Body.String())
	}
	var inspectResp WorkflowInspectResponse
	decodeRecorderBody(t, inspectRR, &inspectResp)
	if inspectResp.RunID != detailRun.ID || inspectResp.ArtifactCount != 2 || inspectResp.NodeCount != 3 {
		t.Fatalf("expected inspect payload, got %#v", inspectResp)
	}

	if got := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+detailRun.ID+"/unknown", nil); got.Code != http.StatusNotFound {
		t.Fatalf("expected endpoint not found 404, got %d", got.Code)
	}
}

func TestServerShouldHandleNestedWorkflowSubresourcePathsAndInvalidEventQueryValues(t *testing.T) {
	server, manager, dir := newServerRouteFixture(t)
	server = NewServer(server.cfg, manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)

	runID := "nested-run"
	runDir := filepath.Join(manager.cfg.RunRoot, runID)
	if err := os.MkdirAll(filepath.Join(runDir, "artifacts", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "alpha", "beta", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(runDir, "events.jsonl"), strings.Join([]string{
		`{"ts":"2026-01-01T00:00:00Z","run_id":"` + runID + `","type":"run.started"}`,
		`{"ts":"2026-01-01T00:00:01Z","run_id":"` + runID + `","type":"run.completed"}`,
	}, "\n")+"\n")
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "alpha", "beta", "1", "result.json"), corerun.NodeResult{
		RunID:      runID,
		NodeID:     "alpha/beta",
		InstanceID: "1",
		Status:     corerun.NodeSuccess,
		Output:     "nested-output",
		Attempts:   1,
	})
	writeJSONFile(filepath.Join(runDir, "artifacts", "index.json"), map[string]corerun.Artifact{
		"nested/path": {
			ID:           "nested/path",
			RunID:        runID,
			Name:         "path.txt",
			RelativePath: filepath.Join("nested", "path.txt"),
			MediaType:    "text/plain",
			SizeBytes:    14,
			Kind:         corerun.ArtifactKindFile,
			CreatedAt:    time.Unix(3, 0).UTC(),
		},
	})
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "nested", "path.txt"), "nested artifact\n")
	addRunRecord(manager, WorkflowRun{
		ID:        runID,
		Workflow:  "demo",
		RunDir:    runDir,
		Status:    corerun.RunSuccess,
		StartedAt: time.Now().Add(-time.Minute),
		Request:   &RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir},
	}, nil)

	eventsRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+runID+"/events?cursor=not-a-number&limit=also-not-a-number", nil)
	if eventsRR.Code != http.StatusOK {
		t.Fatalf("expected invalid event query values to fall back to defaults, got %d: %s", eventsRR.Code, eventsRR.Body.String())
	}
	var eventsResp WorkflowEventsResponse
	decodeRecorderBody(t, eventsRR, &eventsResp)
	if len(eventsResp.Events) != 2 || eventsResp.NextCursor == 0 {
		t.Fatalf("expected event pagination to return both entries, got %#v", eventsResp)
	}

	artifactRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+runID+"/artifacts/nested/path", nil)
	if artifactRR.Code != http.StatusOK {
		t.Fatalf("expected nested artifact route to succeed, got %d: %s", artifactRR.Code, artifactRR.Body.String())
	}
	var artifactResp WorkflowArtifactResponse
	decodeRecorderBody(t, artifactRR, &artifactResp)
	if artifactResp.ID != "nested/path" || artifactResp.RelativePath != filepath.Join("nested", "path.txt") {
		t.Fatalf("expected nested artifact response, got %#v", artifactResp)
	}

	pathRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+runID+"/artifact-path?artifact_id=nested/path", nil)
	if pathRR.Code != http.StatusOK {
		t.Fatalf("expected nested artifact path route to succeed, got %d: %s", pathRR.Code, pathRR.Body.String())
	}
	var pathResp map[string]string
	decodeRecorderBody(t, pathRR, &pathResp)
	if pathResp["artifact_id"] != "nested/path" || !strings.HasSuffix(pathResp["path"], filepath.Join("artifacts", "nested", "path.txt")) {
		t.Fatalf("expected nested artifact path payload, got %#v", pathResp)
	}

	nodeRR := serveJSONRequest(t, server, http.MethodGet, "/v1/workflows/"+runID+"/nodes/alpha/beta", nil)
	if nodeRR.Code != http.StatusOK {
		t.Fatalf("expected nested node route to succeed, got %d: %s", nodeRR.Code, nodeRR.Body.String())
	}
	var nodeResp WorkflowNodeResponse
	decodeRecorderBody(t, nodeRR, &nodeResp)
	if nodeResp.NodeID != "alpha/beta" || len(nodeResp.Instances) != 1 {
		t.Fatalf("expected nested node response, got %#v", nodeResp)
	}
}

func newServerRouteFixture(t *testing.T) (*Server, *Manager, string) {
	t.Helper()
	dir := shortTempDir(t)
	home := filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	writeWorkflowFixture(t, dir, "demo.yaml")

	cfg := Config{
		SocketPath: filepath.Join(dir, "agentflowd.sock"),
		PIDPath:    filepath.Join(dir, "agentflowd.pid"),
		LogPath:    filepath.Join(dir, "agentflowd.log"),
		RunRoot:    filepath.Join(dir, "runs"),
		DBPath:     filepath.Join(dir, "agentflowd.sqlite"),
	}
	store, err := OpenSQLiteRunStore(context.Background(), cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	manager := NewManagerWithStore(cfg, nil, nil, store)
	server := NewServer(cfg, manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)
	return server, manager, dir
}

func startDemoWorkflowRun(t *testing.T, manager *Manager, dir string) WorkflowRun {
	t.Helper()
	run, err := manager.StartWorkflow(RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func addRunningWorkflowRun(t *testing.T, manager *Manager, dir, runID string) WorkflowRun {
	t.Helper()
	runDir := filepath.Join(manager.cfg.RunRoot, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := WorkflowRun{
		ID:        runID,
		Workflow:  "demo",
		RunDir:    runDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now().Add(-time.Minute),
		Request:   &RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir},
	}
	addRunRecord(manager, run, &WorkflowRunService{pause: runworkflow.NewPauseController()})
	return run

}

func addPausedWorkflowRun(t *testing.T, manager *Manager, dir, runID string) WorkflowRun {
	t.Helper()
	runDir := filepath.Join(manager.cfg.RunRoot, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := WorkflowRun{
		ID:        runID,
		Workflow:  "demo",
		RunDir:    runDir,
		Status:    corerun.RunPaused,
		StartedAt: time.Now().Add(-time.Minute),
		Request:   &RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir},
	}
	addRunRecord(manager, run, nil)
	return run
}

func addWaitingApprovalRun(t *testing.T, manager *Manager, dir, runID, approvalMessage string) WorkflowRun {
	t.Helper()
	runDir := filepath.Join(manager.cfg.RunRoot, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	checkpoint := corerun.Checkpoint{
		RunID:  runID,
		Status: corerun.RunWaitingApproval,
		Approval: &corerun.ApprovalCheckpoint{
			NodeID:  "approve",
			Message: approvalMessage,
		},
		Nodes: map[string]corerun.NodeResult{
			"approve": {RunID: runID, NodeID: "approve", Status: corerun.NodePending},
		},
	}
	if err := writeJSONFile(filepath.Join(runDir, "checkpoint.json"), checkpoint); err != nil {
		t.Fatal(err)
	}
	run := WorkflowRun{
		ID:              runID,
		Workflow:        "demo",
		RunDir:          runDir,
		Status:          corerun.RunWaitingApproval,
		StartedAt:       time.Now().Add(-time.Minute),
		Request:         &RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir},
		ApprovalMessage: approvalMessage,
	}
	addRunRecord(manager, run, nil)
	return run
}

func addDetailedWorkflowRun(t *testing.T, manager *Manager, dir, runID string) WorkflowRun {
	t.Helper()
	runDir := filepath.Join(manager.cfg.RunRoot, runID)
	if err := os.MkdirAll(filepath.Join(runDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "alpha", "2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "beta", "1"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeTextFixture(t, filepath.Join(runDir, "events.jsonl"), strings.Join([]string{
		`{"ts":"2026-01-01T00:00:00Z","run_id":"` + runID + `","type":"run.started"}`,
		`{"ts":"2026-01-01T00:00:01Z","run_id":"` + runID + `","type":"agent.usage","data":{"provider":"openai","model":"gpt-4o","input_tokens":1,"output_tokens":2,"total_tokens":3,"cost_usd":0.01}}`,
	}, "\n")+"\n")

	summary := corerun.Summary{
		RunID:    runID,
		Workflow: "demo",
		Status:   corerun.RunSuccess,
		Timeline: []corerun.TimelineEntry{
			{Timestamp: time.Unix(1, 0).UTC(), Type: "run.started"},
			{Timestamp: time.Unix(2, 0).UTC(), Type: "run.completed"},
		},
		AgentUsage:    []corerun.AgentUsage{{Provider: "openai", Model: "gpt-4o", InputTokens: 1, OutputTokens: 2, TotalTokens: 3, CostUSD: 0.01}},
		ArtifactCount: 2,
		DurationMS:    2000,
		FailedNodes:   0,
		Retries:       0,
		AgentCalls:    1,
		BashCalls:     0,
	}
	if err := writeJSONFile(filepath.Join(runDir, "summary.json"), summary); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(runDir, "run.json"), map[string]any{"run_id": runID, "workflow": "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(runDir, "workflow.yaml"), map[string]any{"name": "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(runDir, "normalized.json"), map[string]any{"run_id": runID}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(runDir, "plan.json"), map[string]any{"order": []string{"alpha", "beta"}}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(filepath.Join(runDir, "artifacts", "index.json"), map[string]corerun.Artifact{
		"text": {
			ID:           "text",
			RunID:        runID,
			Name:         "text.txt",
			RelativePath: "text.txt",
			MediaType:    "text/plain",
			SizeBytes:    12,
			Kind:         corerun.ArtifactKindFile,
			CreatedAt:    time.Unix(3, 0).UTC(),
		},
		"nested": {
			ID:           "nested",
			RunID:        runID,
			Name:         "nested.txt",
			RelativePath: filepath.Join("nested", "nested.txt"),
			MediaType:    "text/plain",
			SizeBytes:    14,
			Kind:         corerun.ArtifactKindFile,
			CreatedAt:    time.Unix(4, 0).UTC(),
		},
	}); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "text.txt"), "hello world\n")
	if err := os.MkdirAll(filepath.Join(runDir, "artifacts", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "nested", "nested.txt"), "nested content\n")
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
		RunID:      runID,
		NodeID:     "alpha",
		InstanceID: "1",
		Status:     corerun.NodeSuccess,
		Output:     "alpha-1",
		Attempts:   1,
	})
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "alpha", "2", "result.json"), corerun.NodeResult{
		RunID:      runID,
		NodeID:     "alpha",
		InstanceID: "2",
		Status:     corerun.NodeSuccess,
		Output:     "alpha-2",
		Attempts:   1,
	})
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "beta", "1", "result.json"), corerun.NodeResult{
		RunID:      runID,
		NodeID:     "beta",
		InstanceID: "1",
		Status:     corerun.NodeFailed,
		Error:      "beta failed",
		Attempts:   1,
	})

	run := WorkflowRun{
		ID:        runID,
		Workflow:  "demo",
		RunDir:    runDir,
		Status:    corerun.RunSuccess,
		StartedAt: time.Now().Add(-time.Minute),
		Request:   &RunWorkflowRequest{WorkflowRef: "demo", WorkingDir: dir},
	}
	addRunRecord(manager, run, nil)
	return run
}

func serveJSONRequest(t *testing.T, server *Server, method, path string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	server.routes().ServeHTTP(rr, req)
	return rr
}

func decodeRecorderBody(t *testing.T, rr *httptest.ResponseRecorder, out any) {
	t.Helper()
	if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
		t.Fatalf("decode response body: %v: %s", err, rr.Body.String())
	}
}
