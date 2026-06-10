package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thejerf/suture/v4"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type recordingServiceAdder struct {
	services []suture.Service
}

func (a *recordingServiceAdder) Add(service suture.Service) suture.ServiceToken {
	a.services = append(a.services, service)
	return suture.ServiceToken{}
}

type deletingServiceAdder struct {
	manager  *Manager
	runID    string
	services []suture.Service
}

func (a *deletingServiceAdder) Add(service suture.Service) suture.ServiceToken {
	if a.manager != nil {
		a.manager.mu.Lock()
		delete(a.manager.records, a.runID)
		a.manager.mu.Unlock()
	}
	a.services = append(a.services, service)
	return suture.ServiceToken{}
}

type failingRunStore struct {
	loadErr error
}

func (s *failingRunStore) LoadRuns(context.Context) ([]WorkflowRun, error) {
	return nil, s.loadErr
}

func (s *failingRunStore) UpsertRun(context.Context, WorkflowRun) error {
	return nil
}

func (s *failingRunStore) Close() error {
	return nil
}

func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newCoverageManager(t *testing.T, dir string, maxConcurrentRuns int, runSupervisor serviceAdder, store RunStore) *Manager {
	t.Helper()
	t.Setenv("HOME", filepath.Join(dir, "home"))
	cfg := Config{
		SocketPath:        filepath.Join(dir, "agentflowd.sock"),
		PIDPath:           filepath.Join(dir, "agentflowd.pid"),
		LogPath:           filepath.Join(dir, "agentflowd.log"),
		RunRoot:           filepath.Join(dir, "runs"),
		DBPath:            filepath.Join(dir, "agentflowd.sqlite"),
		MaxConcurrentRuns: maxConcurrentRuns,
	}
	return NewManagerWithStore(cfg, runSupervisor, newDiscardLogger(), store)
}

func writeWorkflowFixture(t *testing.T, dir, name string) {
	t.Helper()
	workflowDir := filepath.Join(dir, "home", ".agentflow", "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	workflowName := strings.TrimSuffix(name, filepath.Ext(name))
	if err := os.WriteFile(filepath.Join(workflowDir, name), []byte(`
version: "1"
name: `+workflowName+`
nodes:
  - id: ok
    kind: noop
`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeJSONFixture(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTextFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
		t.Fatal(err)
	}
}

func addRunRecord(m *Manager, run WorkflowRun, service *WorkflowRunService) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[run.ID] = &runRecord{run: run, service: service}
}

func TestManagerWorkflowDefinitionMethodsReturnConfiguredErrorsWhenDisabled(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	if _, err := manager.ListWorkflowDefinitions(context.Background()); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected disabled workflow definitions error, got %v", err)
	}
	if _, err := manager.GetWorkflowDefinition(context.Background(), "definition"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected disabled workflow definitions error, got %v", err)
	}
	if _, err := manager.CreateWorkflowDefinition(context.Background(), coreworkflow.WorkflowSpec{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected disabled workflow definitions error, got %v", err)
	}
	if _, err := manager.UpdateWorkflowDefinition(context.Background(), "definition", coreworkflow.WorkflowSpec{}); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected disabled workflow definitions error, got %v", err)
	}
	if err := manager.DeleteWorkflowDefinition(context.Background(), "definition"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected disabled workflow definitions error, got %v", err)
	}
}

func TestManagerServeCancelsOutstandingWorkflowServices(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)
	addRunRecord(manager, WorkflowRun{ID: "run-1"}, &WorkflowRunService{})
	addRunRecord(manager, WorkflowRun{ID: "run-2"}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := manager.Serve(ctx); !errors.Is(err, suture.ErrDoNotRestart) {
		t.Fatalf("expected ErrDoNotRestart, got %v", err)
	}
	manager.mu.Lock()
	cancelRequested := manager.records["run-1"].service.cancelRequested
	manager.mu.Unlock()
	if !cancelRequested {
		t.Fatal("expected cancel to be forwarded to active workflow services")
	}
}

func TestManagerStartWorkflowRequiresWorkflowRef(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	if _, err := manager.StartWorkflow(RunWorkflowRequest{}); err == nil || !strings.Contains(err.Error(), "workflow ref is required") {
		t.Fatalf("expected workflow ref error, got %v", err)
	}
}

func TestManagerQueueHelpersHandleMissingRecordsAndErrors(t *testing.T) {
	dir := shortTempDir(t)
	writeWorkflowFixture(t, dir, "noop.yaml")
	manager := newCoverageManager(t, dir, 1, nil, nil)
	manager.cfg.MaxConcurrentRuns = -1

	now := time.Now()
	queued := WorkflowRun{
		ID:        "queued",
		Workflow:  "noop",
		RunDir:    filepath.Join(dir, "runs", "queued"),
		Status:    corerun.RunQueued,
		StartedAt: now,
		QueuedAt:  now,
		Request: &RunWorkflowRequest{
			WorkflowRef:      "noop",
			WorkingDir:       dir,
			FakeProviderPath: filepath.Join(dir, "fake-provider.json"),
		},
	}
	writeJSONFixture(t, queued.Request.FakeProviderPath, map[string]any{})
	running := queued
	running.ID = "running"
	running.Status = corerun.RunRunning
	queuedNilRequest := queued
	queuedNilRequest.ID = "queued-nil-request"
	queuedNilRequest.Request = nil

	addRunRecord(manager, queued, nil)
	addRunRecord(manager, running, nil)
	addRunRecord(manager, queuedNilRequest, nil)

	manager.mu.Lock()
	manager.queue = []string{"missing", "running", "queued-nil-request"}
	manager.sortQueueLocked()
	manager.mu.Unlock()

	manager.promoteQueue()

	manager.mu.Lock()
	if len(manager.queue) != 0 {
		t.Fatalf("expected queue to drain, got %v", manager.queue)
	}
	if got := manager.records["queued-nil-request"].run.Status; got != corerun.RunQueued {
		t.Fatalf("expected queued run without request to remain queued, got %s", got)
	}
	manager.mu.Unlock()

	manager.mu.Lock()
	manager.startRunLocked("queued")
	manager.mu.Unlock()
	manager.mu.Lock()
	queuedRun := manager.records["queued"].run
	manager.mu.Unlock()
	if queuedRun.Status != corerun.RunRunning {
		t.Fatalf("expected queued run to transition to running, got %s", queuedRun.Status)
	}
}

func TestManagerCancelPauseAndResumeBranches(t *testing.T) {
	t.Run("cancel workflow branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		if _, err := manager.CancelWorkflow("missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		runDir := filepath.Join(dir, "run-cancel")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "plan.json"), map[string]any{
			"order": []string{"alpha"},
		})
		writeJSONFixture(t, filepath.Join(runDir, "summary.json"), corerun.Summary{
			StartedAt: time.Now().Add(-time.Minute),
			Status:    corerun.RunRunning,
		})
		queued := WorkflowRun{
			ID:        "queued",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunQueued,
			StartedAt: time.Now().Add(-time.Minute),
			QueuedAt:  time.Now().Add(-time.Minute),
		}
		running := WorkflowRun{
			ID:        "running",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now().Add(-time.Minute),
		}
		paused := WorkflowRun{
			ID:            "paused",
			Workflow:      "noop",
			RunDir:        runDir,
			Status:        corerun.RunPaused,
			StartedAt:     time.Now().Add(-time.Minute),
			PausedAt:      time.Now().Add(-time.Second),
			PauseReason:   "manual",
			FailureReason: "pause reason",
		}
		waitingApproval := WorkflowRun{
			ID:              "approval",
			Workflow:        "noop",
			RunDir:          runDir,
			Status:          corerun.RunWaitingApproval,
			StartedAt:       time.Now().Add(-time.Minute),
			ApprovalAt:      time.Now().Add(-time.Second),
			ApprovalNodeID:  "approve-node",
			ApprovalMessage: "approve me",
		}
		addRunRecord(manager, queued, nil)
		addRunRecord(manager, running, nil)
		addRunRecord(manager, paused, &WorkflowRunService{})
		addRunRecord(manager, waitingApproval, &WorkflowRunService{})

		cancelledQueued, err := manager.CancelWorkflow("queued")
		if err != nil {
			t.Fatal(err)
		}
		if cancelledQueued.Status != corerun.RunCancelled {
			t.Fatalf("expected queued run to be cancelled, got %s", cancelledQueued.Status)
		}

		cancelledRunning, err := manager.CancelWorkflow("running")
		if err != nil {
			t.Fatal(err)
		}
		if cancelledRunning.Status != corerun.RunCancelled || cancelledRunning.Error == "" {
			t.Fatalf("expected running run to be cancelled with an error, got %#v", cancelledRunning)
		}
		assertFileContains(t, filepath.Join(runDir, "summary.json"), `"status": "cancelled"`)

		cancelledPaused, err := manager.CancelWorkflow("paused")
		if err != nil {
			t.Fatal(err)
		}
		if cancelledPaused.Status != corerun.RunCancelled || !cancelledPaused.PausedAt.IsZero() || cancelledPaused.PauseReason != "" {
			t.Fatalf("expected paused run to clear pause metadata, got %#v", cancelledPaused)
		}

		cancelledApproval, err := manager.CancelWorkflow("approval")
		if err != nil {
			t.Fatal(err)
		}
		if cancelledApproval.Status != corerun.RunCancelled || !cancelledApproval.ApprovalAt.IsZero() || cancelledApproval.ApprovalNodeID != "" || cancelledApproval.ApprovalMessage != "" {
			t.Fatalf("expected approval run to clear approval metadata, got %#v", cancelledApproval)
		}
	})

	t.Run("pause workflow branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		if _, err := manager.PauseWorkflow("missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		paused := WorkflowRun{
			ID:          "already-paused",
			Workflow:    "noop",
			RunDir:      filepath.Join(dir, "run-paused"),
			Status:      corerun.RunPaused,
			StartedAt:   time.Now(),
			PausedAt:    time.Now(),
			PauseReason: "manual",
		}
		addRunRecord(manager, paused, &WorkflowRunService{})
		gotPaused, err := manager.PauseWorkflow("already-paused")
		if err != nil {
			t.Fatal(err)
		}
		if gotPaused.Status != corerun.RunPaused {
			t.Fatalf("expected paused run to remain paused, got %s", gotPaused.Status)
		}

		terminal := WorkflowRun{
			ID:        "terminal",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-terminal"),
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
		}
		addRunRecord(manager, terminal, &WorkflowRunService{})
		if _, err := manager.PauseWorkflow("terminal"); err == nil || !strings.Contains(err.Error(), "already success") {
			t.Fatalf("expected terminal pause error, got %v", err)
		}

		running := WorkflowRun{
			ID:        "running",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-running"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.PauseWorkflow("running"); err == nil || !strings.Contains(err.Error(), "not active in this daemon process") {
			t.Fatalf("expected inactive pause error, got %v", err)
		}

		service := NewWorkflowRunService(nil, nil, RunWorkflowRequest{}, "running-active", false)
		active := WorkflowRun{
			ID:        "running-active",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-active"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}
		addRunRecord(manager, active, service)
		gotRunning, err := manager.PauseWorkflow("running-active")
		if err != nil {
			t.Fatal(err)
		}
		if !service.pause.Requested() {
			t.Fatal("expected pause request to be forwarded to the service")
		}
		if gotRunning.PauseReason != string(corerun.PauseReasonManual) {
			t.Fatalf("expected manual pause reason, got %q", gotRunning.PauseReason)
		}
	})

	t.Run("resume workflow branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, 0, nil, nil)
		manager.cfg.MaxConcurrentRuns = 0

		if _, err := manager.ResumeWorkflow("missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		running := WorkflowRun{
			ID:        "running",
			Workflow:  "noop",
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.ResumeWorkflow("running"); err == nil || !strings.Contains(err.Error(), "only paused runs can be resumed") {
			t.Fatalf("expected resume status error, got %v", err)
		}

		pausedNoRequest := WorkflowRun{
			ID:        "paused-no-request",
			Workflow:  "noop",
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
		}
		addRunRecord(manager, pausedNoRequest, nil)
		if _, err := manager.ResumeWorkflow("paused-no-request"); err == nil || !strings.Contains(err.Error(), "has no persisted request") {
			t.Fatalf("expected missing request error, got %v", err)
		}

		paused := WorkflowRun{
			ID:        "paused",
			Workflow:  "noop",
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, paused, nil)
		resumed, err := manager.ResumeWorkflow("paused")
		if err != nil {
			t.Fatal(err)
		}
		if resumed.Status != corerun.RunQueued || !resumed.ResumeQueued {
			t.Fatalf("expected paused run to be queued for resume, got %#v", resumed)
		}
	})
}

func TestManagerApprovalRejectRetryAndRerunBranches(t *testing.T) {
	t.Run("approve workflow branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		adder := &recordingServiceAdder{}
		manager := newCoverageManager(t, dir, 1, adder, nil)

		if _, err := manager.ApproveWorkflow("missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		running := WorkflowRun{
			ID:        "running",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-running"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.ApproveWorkflow("running"); err == nil || !strings.Contains(err.Error(), "only wait_approval runs can be approved") {
			t.Fatalf("expected status error, got %v", err)
		}

		noRequest := WorkflowRun{
			ID:        "no-request",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-no-request"),
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
		}
		addRunRecord(manager, noRequest, nil)
		if _, err := manager.ApproveWorkflow("no-request"); err == nil || !strings.Contains(err.Error(), "has no persisted request") {
			t.Fatalf("expected missing request error, got %v", err)
		}

		noRunDir := WorkflowRun{
			ID:        "no-run-dir",
			Workflow:  "noop",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, noRunDir, nil)
		if _, err := manager.ApproveWorkflow("no-run-dir"); err == nil || !strings.Contains(err.Error(), "has no run directory") {
			t.Fatalf("expected run dir error, got %v", err)
		}

		runDir := filepath.Join(dir, "run-approve")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "plan.json"), map[string]any{
			"order": []string{"approval-node"},
		})
		checkpoint := corerun.Checkpoint{
			RunID:     "approve",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "please approve",
			},
		}
		writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), checkpoint)
		waitingApproval := WorkflowRun{
			ID:        "approve",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, waitingApproval, nil)
		got, err := manager.ApproveWorkflow("approve")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunRunning {
			t.Fatalf("expected approval to resume the run, got %s", got.Status)
		}
		if len(adder.services) != 1 {
			t.Fatalf("expected resumed service to be added, got %d", len(adder.services))
		}
		data, err := os.ReadFile(filepath.Join(runDir, "checkpoint.json"))
		if err != nil {
			t.Fatal(err)
		}
		var updatedCheckpoint corerun.Checkpoint
		if err := json.Unmarshal(data, &updatedCheckpoint); err != nil {
			t.Fatal(err)
		}
		if updatedCheckpoint.Approval != nil || updatedCheckpoint.Status != corerun.RunRunning {
			t.Fatalf("expected checkpoint approval to be cleared, got %#v", updatedCheckpoint)
		}
		if _, ok := updatedCheckpoint.Nodes["approval-node"]; !ok {
			t.Fatal("expected approval node result to be materialized")
		}

		manager.runSupervisor = &deletingServiceAdder{manager: manager, runID: "approve-delete"}
		approveDeleteDir := filepath.Join(dir, "run-approve-delete")
		if err := os.MkdirAll(approveDeleteDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(approveDeleteDir, "plan.json"), map[string]any{
			"order": []string{"approval-node"},
		})
		writeJSONFixture(t, filepath.Join(approveDeleteDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "approve-delete",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "delete me",
			},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-delete",
			Workflow:  "noop",
			RunDir:    approveDeleteDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.ApproveWorkflow("approve-delete"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("reject workflow branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, 0, nil, nil)

		if _, err := manager.RejectWorkflow("missing", ""); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		running := WorkflowRun{
			ID:        "running",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-running"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.RejectWorkflow("running", ""); err == nil || !strings.Contains(err.Error(), "only wait_approval runs can be rejected") {
			t.Fatalf("expected status error, got %v", err)
		}

		runDir := filepath.Join(dir, "run-reject")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "plan.json"), map[string]any{
			"order": []string{"approval-node"},
		})
		writeJSONFixture(t, filepath.Join(runDir, "summary.json"), corerun.Summary{
			StartedAt: time.Now().Add(-time.Minute),
			Status:    corerun.RunRunning,
		})
		writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "reject",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "reject me",
			},
		})
		waitingApproval := WorkflowRun{
			ID:              "reject",
			Workflow:        "noop",
			RunDir:          runDir,
			Status:          corerun.RunWaitingApproval,
			StartedAt:       time.Now().Add(-time.Minute),
			ApprovalMessage: "reject me",
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, waitingApproval, nil)
		got, err := manager.RejectWorkflow("reject", "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunFailed || got.Error != "approval rejected: reject me" {
			t.Fatalf("expected rejection reason derived from approval message, got %#v", got)
		}
		assertFileContains(t, filepath.Join(runDir, "summary.json"), `"status": "failed"`)
		if _, err := os.Stat(filepath.Join(runDir, "checkpoint.json")); !os.IsNotExist(err) {
			t.Fatalf("expected checkpoint to be cleared, got %v", err)
		}

		plainDir := filepath.Join(dir, "run-reject-plain")
		if err := os.MkdirAll(plainDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(plainDir, "plan.json"), map[string]any{
			"order": []string{"approval-node"},
		})
		writeJSONFixture(t, filepath.Join(plainDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "reject-plain",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
		})
		plain := WorkflowRun{
			ID:        "reject-plain",
			Workflow:  "noop",
			RunDir:    plainDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, plain, nil)
		got, err = manager.RejectWorkflow("reject-plain", "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Error != "approval rejected" {
			t.Fatalf("expected default rejection reason, got %#v", got.Error)
		}
	})

	t.Run("retry and rerun branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		adder := &recordingServiceAdder{}
		manager := newCoverageManager(t, dir, 1, adder, nil)

		if _, err := manager.RetryNode("missing", "alpha"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		paused := WorkflowRun{
			ID:        "retry",
			Workflow:  "noop",
			RunDir:    "",
			Status:    corerun.RunPaused,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, paused, nil)
		if _, err := manager.RetryNode("retry", "alpha"); err == nil || !strings.Contains(err.Error(), "has no run directory") {
			t.Fatalf("expected retry run dir error, got %v", err)
		}

		badRetryDir := filepath.Join(dir, "run-retry-bad")
		if err := os.MkdirAll(badRetryDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(badRetryDir, "checkpoint.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "retry-bad",
			Workflow:  "noop",
			RunDir:    badRetryDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RetryNode("retry-bad", "alpha"); err == nil {
			t.Fatal("expected invalid retry checkpoint to fail")
		}

		retryDir := filepath.Join(dir, "run-retry-ok")
		if err := os.MkdirAll(retryDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(retryDir, "plan.json"), map[string]any{
			"order": []string{"alpha", "beta"},
		})
		writeJSONFixture(t, filepath.Join(retryDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "retry-ok",
			Status:    corerun.RunPaused,
			StartedAt: time.Now().Add(-time.Minute),
			Nodes: map[string]corerun.NodeResult{
				"alpha": {
					NodeID: "alpha",
					Status: corerun.NodeSuccess,
				},
			},
		})
		retryRun := WorkflowRun{
			ID:        "retry-ok",
			Workflow:  "noop",
			RunDir:    retryDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, retryRun, nil)
		got, err := manager.RetryNode("retry-ok", "alpha")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunRunning {
			t.Fatalf("expected retry to resume run, got %s", got.Status)
		}
		if len(adder.services) != 1 {
			t.Fatalf("expected resumed retry service to be added, got %d", len(adder.services))
		}
		data, err := os.ReadFile(filepath.Join(retryDir, "checkpoint.json"))
		if err != nil {
			t.Fatal(err)
		}
		var updatedRetry corerun.Checkpoint
		if err := json.Unmarshal(data, &updatedRetry); err != nil {
			t.Fatal(err)
		}
		if updatedRetry.RetryNodeID != "alpha" || updatedRetry.Status != corerun.RunRunning {
			t.Fatalf("expected retry checkpoint to be updated, got %#v", updatedRetry)
		}
		if _, ok := updatedRetry.Nodes["alpha"]; ok {
			t.Fatal("expected retried node result to be removed")
		}

		if _, err := manager.RerunPartial("missing", "alpha"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected not exist, got %v", err)
		}

		terminal := WorkflowRun{
			ID:        "rerun",
			Workflow:  "noop",
			RunDir:    "",
			Status:    corerun.RunSuccess,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, terminal, nil)
		if _, err := manager.RerunPartial("rerun", "alpha"); err == nil || !strings.Contains(err.Error(), "has no run directory") {
			t.Fatalf("expected rerun run dir error, got %v", err)
		}

		missingPlanDir := filepath.Join(dir, "run-rerun-missing-plan")
		if err := os.MkdirAll(missingPlanDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(missingPlanDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "rerun-missing-plan",
			Status:    corerun.RunSuccess,
			StartedAt: time.Now().Add(-time.Minute),
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
			},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-missing-plan",
			Workflow:  "noop",
			RunDir:    missingPlanDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-missing-plan", "alpha"); err == nil {
			t.Fatal("expected missing plan to fail rerun")
		}

		rerunDir := filepath.Join(dir, "run-rerun-ok")
		if err := os.MkdirAll(rerunDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(rerunDir, "plan.json"), map[string]any{
			"order": []string{"alpha", "beta", "gamma"},
		})
		writeJSONFixture(t, filepath.Join(rerunDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "rerun-ok",
			Status:    corerun.RunSuccess,
			StartedAt: time.Now().Add(-time.Minute),
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
				"beta":  {NodeID: "beta", Status: corerun.NodeSuccess},
				"gamma": {NodeID: "gamma", Status: corerun.NodeSuccess},
			},
		})
		writeJSONFixture(t, filepath.Join(rerunDir, "summary.json"), corerun.Summary{
			StartedAt: time.Now().Add(-time.Minute),
			Status:    corerun.RunSuccess,
		})
		rerunRun := WorkflowRun{
			ID:        "rerun-ok",
			Workflow:  "noop",
			RunDir:    rerunDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, rerunRun, nil)
		got, err = manager.RerunPartial("rerun-ok", "beta")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunRunning {
			t.Fatalf("expected rerun to resume run, got %s", got.Status)
		}
		if len(adder.services) != 2 {
			t.Fatalf("expected rerun service to be added, got %d", len(adder.services))
		}
		data, err = os.ReadFile(filepath.Join(rerunDir, "checkpoint.json"))
		if err != nil {
			t.Fatal(err)
		}
		var updatedRerun corerun.Checkpoint
		if err := json.Unmarshal(data, &updatedRerun); err != nil {
			t.Fatal(err)
		}
		if updatedRerun.Cursor != 1 || updatedRerun.Status != corerun.RunRunning {
			t.Fatalf("expected rerun checkpoint cursor/status update, got %#v", updatedRerun)
		}
		if _, ok := updatedRerun.Nodes["beta"]; ok {
			t.Fatal("expected rerun target node to be removed")
		}
		if _, ok := updatedRerun.Nodes["gamma"]; ok {
			t.Fatal("expected rerun tail node to be removed")
		}
	})
}

func TestManagerUtilityHelpersCoverBranches(t *testing.T) {
	t.Run("request pause and queue helpers", func(t *testing.T) {
		var nilService *WorkflowRunService
		nilService.RequestPause()
		service := NewWorkflowRunService(nil, nil, RunWorkflowRequest{}, "run", false)
		service.RequestPause()
		if !service.pause.Requested() {
			t.Fatal("expected request pause to set the pause controller")
		}

		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)
		manager.clearCheckpointForRun("missing")

		runDir := filepath.Join(dir, "run-clear")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		addRunRecord(manager, WorkflowRun{ID: "clear-empty", RunDir: "", Status: corerun.RunQueued}, nil)
		manager.clearCheckpointForRun("clear-empty")

		checkpointPath := filepath.Join(runDir, "checkpoint.json")
		writeTextFixture(t, checkpointPath, "{}")
		addRunRecord(manager, WorkflowRun{ID: "clear", RunDir: runDir, Status: corerun.RunPaused}, nil)
		manager.clearCheckpointForRun("clear")
		if _, err := os.Stat(checkpointPath); !os.IsNotExist(err) {
			t.Fatalf("expected checkpoint to be removed, got %v", err)
		}

		err := writeJSONFile(filepath.Join(dir, "bad.json"), map[string]any{
			"bad": make(chan int),
		})
		if err == nil {
			t.Fatal("expected writeJSONFile to reject unsupported values")
		}
	})

	t.Run("artifact path validation and file helpers", func(t *testing.T) {
		dir := shortTempDir(t)
		artifactDir := filepath.Join(dir, "artifacts")
		if err := os.MkdirAll(filepath.Join(artifactDir, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(artifactDir, "text.txt"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(artifactDir, "nested", "payload.bin"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("text.txt", filepath.Join(artifactDir, "symlink.txt")); err != nil {
			t.Fatal(err)
		}

		if err := validateArtifactRelativePath(""); err == nil {
			t.Fatal("expected empty path validation failure")
		}
		if err := validateArtifactRelativePath("/absolute"); err == nil {
			t.Fatal("expected absolute path validation failure")
		}
		if err := validateArtifactRelativePath("../escape"); err == nil {
			t.Fatal("expected traversal validation failure")
		}
		if err := validateArtifactRelativePath("nested/../../escape"); err == nil {
			t.Fatal("expected escaped path validation failure")
		}
		if err := validateArtifactRelativePath("nested/payload.bin"); err != nil {
			t.Fatalf("expected relative path to be accepted, got %v", err)
		}
		// The trailing prefix guard in validateArtifactRelativePath is redundant on
		// cleaned Unix paths because the earlier ".." containment check already
		// rejects every reachable traversal case.

		if err := validateArtifactAncestors(artifactDir, "nested/payload.bin"); err != nil {
			t.Fatalf("expected nested path to pass ancestor checks, got %v", err)
		}
		if err := validateArtifactAncestors(artifactDir, "symlink.txt"); err == nil {
			t.Fatal("expected symlink ancestor rejection")
		}
		if err := validateArtifactAncestors(artifactDir, "text.txt/child"); err == nil {
			t.Fatal("expected non-directory ancestor rejection")
		}
		if err := validateArtifactAncestors(artifactDir, string([]byte{'b', 0})); err == nil {
			t.Fatal("expected invalid path error")
		}

		if !isSymlink(filepath.Join(artifactDir, "symlink.txt")) {
			t.Fatal("expected symlink detection to succeed")
		}
		if isSymlink(filepath.Join(artifactDir, "text.txt")) {
			t.Fatal("expected regular file to not be reported as symlink")
		}

		if got := detectFileContentType(filepath.Join(artifactDir, "text.txt")); !strings.HasPrefix(got, "text/") {
			t.Fatalf("expected text content type, got %q", got)
		}
		if got := detectFileContentType(artifactDir); got != "" {
			t.Fatalf("expected directory content type fallback, got %q", got)
		}
		if got := detectFileContentType(filepath.Join(artifactDir, "missing.txt")); got != "" {
			t.Fatalf("expected missing file to return empty content type, got %q", got)
		}
		if isSymlink(filepath.Join(artifactDir, "missing.txt")) {
			t.Fatal("expected missing path to not be reported as a symlink")
		}

		if got, ok := numericValue(float64(12)); !ok || got != 12 {
			t.Fatalf("expected float numeric value, got %d %v", got, ok)
		}
		if got, ok := numericValue(float32(15)); !ok || got != 15 {
			t.Fatalf("expected float32 numeric value, got %d %v", got, ok)
		}
		if got, ok := numericValue(int(16)); !ok || got != 16 {
			t.Fatalf("expected int numeric value, got %d %v", got, ok)
		}
		if got, ok := numericValue(int64(13)); !ok || got != 13 {
			t.Fatalf("expected int64 numeric value, got %d %v", got, ok)
		}
		if got, ok := numericValue(json.Number("14")); !ok || got != 14 {
			t.Fatalf("expected json number numeric value, got %d %v", got, ok)
		}
		if _, ok := numericValue("bad"); ok {
			t.Fatal("expected numericValue to reject strings")
		}

		if got, ok := floatValue(float64(1.5)); !ok || got != 1.5 {
			t.Fatalf("expected float numeric value, got %f %v", got, ok)
		}
		if got, ok := floatValue(float32(2.5)); !ok || got != 2.5 {
			t.Fatalf("expected float32 float value, got %f %v", got, ok)
		}
		if got, ok := floatValue(int(2)); !ok || got != 2 {
			t.Fatalf("expected int float value, got %f %v", got, ok)
		}
		if got, ok := floatValue(int64(2)); !ok || got != 2 {
			t.Fatalf("expected int64 float value, got %f %v", got, ok)
		}
		if got, ok := floatValue(json.Number("3.5")); !ok || got != 3.5 {
			t.Fatalf("expected json number float value, got %f %v", got, ok)
		}
		if _, ok := floatValue("bad"); ok {
			t.Fatal("expected floatValue to reject strings")
		}

		secretMasker := corerun.NewSecretMasker(map[string]any{"token": "secret"})
		masked := maskMap(secretMasker, map[string]any{"token": "secret", "nested": map[string]any{"token": "secret"}})
		if masked["token"] == "secret" {
			t.Fatal("expected maskMap to mask top-level secrets")
		}
		if masked["nested"] == nil {
			t.Fatal("expected maskMap to preserve nested values")
		}
		if maskMap(secretMasker, nil) != nil {
			t.Fatal("expected nil map to remain nil")
		}

		indexPath := filepath.Join(artifactDir, "index.json")
		indexValue := map[string]corerun.Artifact{
			"a": {ID: "a", RelativePath: "text.txt"},
		}
		writeJSONFixture(t, indexPath, indexValue)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)
		index, err := manager.loadArtifactIndex(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(index) != 1 {
			t.Fatalf("expected one indexed artifact, got %d", len(index))
		}
		if _, err := manager.loadArtifactIndex(filepath.Join(dir, "missing")); err != nil {
			t.Fatalf("expected missing artifact index to be ignored, got %v", err)
		}
		nullIndexDir := filepath.Join(dir, "null-index")
		if err := os.MkdirAll(filepath.Join(nullIndexDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(nullIndexDir, "artifacts", "index.json"), "null")
		nullIndex, err := manager.loadArtifactIndex(nullIndexDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(nullIndex) != 0 {
			t.Fatalf("expected null artifact index to normalize to empty map, got %#v", nullIndex)
		}
		invalidIndexDir := filepath.Join(dir, "invalid-index")
		if err := os.MkdirAll(filepath.Join(invalidIndexDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(invalidIndexDir, "artifacts", "index.json"), "{")
		if _, err := manager.loadArtifactIndex(invalidIndexDir); err == nil {
			t.Fatal("expected invalid artifact index to fail")
		}

		count, err := manager.countArtifacts(dir)
		if err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("expected indexed artifact count, got %d", count)
		}
		fallbackCount, err := manager.countArtifacts(filepath.Join(dir, "fallback"))
		if err != nil {
			t.Fatal(err)
		}
		if fallbackCount != 0 {
			t.Fatalf("expected missing fallback directory to report 0, got %d", fallbackCount)
		}

		if count, err := manager.countNodeResults(filepath.Join(dir, "missing")); err != nil || count != 0 {
			t.Fatalf("expected missing node directory to report zero results, got %d %v", count, err)
		}

		fallbackRunDir := filepath.Join(dir, "fallback-run")
		if err := os.MkdirAll(filepath.Join(fallbackRunDir, "artifacts", "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(fallbackRunDir, "artifacts", "nested", "payload.txt"), "payload")
		if err := os.Symlink("nested/payload.txt", filepath.Join(fallbackRunDir, "artifacts", "linked.txt")); err != nil {
			t.Fatal(err)
		}
		scanned, err := manager.fallbackScanArtifacts(fallbackRunDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(scanned) != 1 {
			t.Fatalf("expected fallback scanner to skip symlinked artifact, got %#v", scanned)
		}
	})
}

func TestManagerReadModelsAndRefreshHelpersUseFixtures(t *testing.T) {
	dir := shortTempDir(t)
	writeWorkflowFixture(t, dir, "noop.yaml")
	adder := &recordingServiceAdder{}
	manager := newCoverageManager(t, dir, 1, adder, nil)

	runDir := filepath.Join(dir, "run-read-models")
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

	writeJSONFixture(t, filepath.Join(runDir, "plan.json"), map[string]any{
		"order": []string{"alpha", "beta", "gamma"},
	})
	writeJSONFixture(t, filepath.Join(runDir, "summary.json"), corerun.Summary{
		RunID:     "read-models",
		Workflow:  "noop",
		Status:    corerun.RunRunning,
		StartedAt: time.Now().Add(-time.Minute),
	})
	writeTextFixture(t, filepath.Join(runDir, "workflow.yaml"), "token: secret\n")
	writeJSONFixture(t, filepath.Join(runDir, "normalized.json"), map[string]any{
		"token": "secret",
	})
	writeJSONFixture(t, filepath.Join(runDir, "run.json"), map[string]any{
		"workflow": "noop",
	})
	writeTextFixture(t, filepath.Join(runDir, "events.jsonl"), strings.Join([]string{
		`{"ts":"2026-01-01T00:00:00Z","run_id":"read-models","type":"node.started","node_id":"alpha","data":{"token":"secret"}}`,
		`{"ts":"2026-01-01T00:00:01Z","run_id":"read-models","type":"node.completed","node_id":"alpha"}`,
		`{"ts":"2026-01-01T00:00:02Z","run_id":"read-models","type":"run.wait_approval","node_id":"beta","data":{"message":"review","node_id":"beta"}}`,
		`{"ts":"2026-01-01T00:00:03Z","run_id":"read-models","type":"run.resumed"}`,
		`{"ts":"2026-01-01T00:00:04Z","run_id":"read-models","type":"agent.usage","data":{"provider":"codex","model":"gpt","input_tokens":1,"output_tokens":2,"total_tokens":3,"cost_usd":4.5}}`,
		`not-json`,
	}, "\n")+"\n")
	writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), corerun.Checkpoint{
		RunID:     "read-models",
		Status:    corerun.RunWaitingApproval,
		StartedAt: time.Now().Add(-time.Minute),
		Approval: &corerun.ApprovalCheckpoint{
			NodeID:  "beta",
			Message: "review",
		},
		Nodes: map[string]corerun.NodeResult{
			"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
		},
	})
	writeJSONFixture(t, filepath.Join(runDir, "artifacts", "index.json"), map[string]corerun.Artifact{
		"text": {
			ID:           "text",
			RunID:        "read-models",
			Name:         "text.txt",
			RelativePath: "text.txt",
			MediaType:    "text/plain",
			SizeBytes:    5,
			CreatedAt:    time.Now(),
			Kind:         corerun.ArtifactKindCustom,
		},
		"binary": {
			ID:           "binary",
			RunID:        "read-models",
			Name:         "binary.bin",
			RelativePath: "binary.bin",
			MediaType:    "application/octet-stream",
			SizeBytes:    3,
			CreatedAt:    time.Now(),
			Kind:         corerun.ArtifactKindFile,
		},
	})
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "text.txt"), "token secret")
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "binary.bin"), string([]byte{0x00, 0x01, 0x02}))
	if err := os.MkdirAll(filepath.Join(runDir, "artifacts", "fallback"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(runDir, "artifacts", "fallback", "nested.txt"), "nested")
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "alpha", "2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "nodes", "beta", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
		RunID:      "read-models",
		NodeID:     "alpha",
		InstanceID: "1",
		Index:      func() *int { i := 1; return &i }(),
		Status:     corerun.NodeSuccess,
		Output:     "secret",
		Duration:   10 * time.Millisecond,
		Attempts:   1,
	})
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "alpha", "2", "result.json"), corerun.NodeResult{
		RunID:      "read-models",
		NodeID:     "alpha",
		InstanceID: "2",
		Index:      func() *int { i := 2; return &i }(),
		Status:     corerun.NodeSuccess,
		Output:     "secret",
	})
	writeJSONFixture(t, filepath.Join(runDir, "nodes", "beta", "1", "result.json"), corerun.NodeResult{
		RunID:      "read-models",
		NodeID:     "beta",
		InstanceID: "1",
		Status:     corerun.NodeFailed,
		Error:      "boom",
	})

	run := WorkflowRun{
		ID:        "read-models",
		Workflow:  "noop",
		RunDir:    runDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now().Add(-time.Minute),
		Request: &RunWorkflowRequest{
			WorkflowRef: "noop",
			WorkingDir:  dir,
			Vars: map[string]any{
				"token": "secret",
			},
		},
	}
	addRunRecord(manager, run, nil)

	logs, err := manager.WorkflowLogs("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatal("expected workflow logs to be collected")
	}

	events, err := manager.WorkflowEvents("read-models", -3, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(events.Events) == 0 || !events.HasMore {
		t.Fatalf("expected paginated events, got %#v", events)
	}
	if events.Events[0].Data["token"] == "secret" {
		t.Fatal("expected secrets in events to be masked")
	}

	artifacts, err := manager.WorkflowArtifacts("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Artifacts) != 2 {
		t.Fatalf("expected indexed artifacts, got %#v", artifacts.Artifacts)
	}

	artifact, err := manager.WorkflowArtifact("read-models", "text")
	if err != nil {
		t.Fatal(err)
	}
	if !artifact.IsText || artifact.Encoding != "text" || !strings.Contains(artifact.TextContent, "[REDACTED]") {
		t.Fatalf("expected masked inline text artifact, got %#v", artifact)
	}

	path, err := manager.WorkflowArtifactPath("read-models", "text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, filepath.Join("artifacts", "text.txt")) {
		t.Fatalf("expected resolved artifact path, got %q", path)
	}

	nodes, err := manager.WorkflowNodes("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Nodes) != 3 {
		t.Fatalf("expected all node results, got %#v", nodes.Nodes)
	}
	if nodes.Nodes[0].NodeID != "alpha" || nodes.Nodes[0].InstanceID != "1" {
		t.Fatalf("expected sorted node results, got %#v", nodes.Nodes)
	}
	if nodes.Nodes[0].Output == "secret" {
		t.Fatal("expected node outputs to be masked")
	}

	node, err := manager.WorkflowNode("read-models", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(node.Instances) != 2 {
		t.Fatalf("expected both alpha node instances, got %#v", node.Instances)
	}

	summary, err := manager.WorkflowSummary("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if len(summary.Summary.Timeline) == 0 || len(summary.Summary.AgentUsage) == 0 {
		t.Fatalf("expected summary diagnostics to be loaded, got %#v", summary.Summary)
	}

	timeline, err := manager.WorkflowTimeline("read-models", -5, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(timeline.Entries) != 1 || !timeline.HasMore {
		t.Fatalf("expected paginated timeline, got %#v", timeline)
	}

	inspect, err := manager.WorkflowInspect("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if inspect.NodeCount == 0 || inspect.ArtifactCount == 0 {
		t.Fatalf("expected inspect to count nodes and artifacts, got %#v", inspect)
	}

	plan, err := manager.WorkflowPlan("read-models")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Workflow == "" || plan.Plan["order"] == nil {
		t.Fatalf("expected workflow plan data, got %#v", plan)
	}

	if _, err := manager.WorkflowArtifact("read-models", "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing artifact error, got %v", err)
	}
	if _, err := manager.WorkflowNode("read-models", "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing node error, got %v", err)
	}
}

func TestManagerDirectBranchCoverage(t *testing.T) {
	t.Run("queue ordering and persisted runs", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		startedAt := time.Now()
		manager.records["later"] = &runRecord{run: WorkflowRun{
			ID:        "later",
			Workflow:  "noop",
			StartedAt: startedAt.Add(time.Minute),
			QueuedAt:  startedAt,
			Priority:  1,
		}}
		manager.records["earlier"] = &runRecord{run: WorkflowRun{
			ID:        "earlier",
			Workflow:  "noop",
			StartedAt: startedAt,
			QueuedAt:  startedAt,
			Priority:  1,
		}}
		manager.records["other"] = &runRecord{run: WorkflowRun{
			ID:        "other",
			Workflow:  "noop",
			StartedAt: startedAt.Add(2 * time.Minute),
			QueuedAt:  startedAt,
			Priority:  2,
		}}
		manager.queue = []string{"later", "missing", "earlier", "other"}
		manager.sortQueueLocked()
		if len(manager.queue) != 4 {
			t.Fatalf("expected queue to retain all entries, got %v", manager.queue)
		}

		manager.records["listed1"] = &runRecord{run: WorkflowRun{ID: "listed1", Workflow: "noop", StartedAt: startedAt.Add(time.Hour)}}
		manager.records["listed2"] = &runRecord{run: WorkflowRun{ID: "listed2", Workflow: "noop", StartedAt: startedAt}}
		runs := manager.ListWorkflows()
		if len(runs) < 2 || runs[0].StartedAt.Before(runs[1].StartedAt) {
			t.Fatalf("expected list to sort newest runs first, got %#v", runs)
		}

		if _, ok := manager.workflowRunSnapshot("missing"); ok {
			t.Fatal("expected missing workflow snapshot to be absent")
		}
		if got, ok := manager.workflowRunSnapshot("listed1"); !ok || got.ID != "listed1" {
			t.Fatalf("expected snapshot lookup to return stored run, got %#v %v", got, ok)
		}

		loadedStore := &fakeRunStore{runs: []WorkflowRun{
			{
				ID:        "running",
				Workflow:  "noop",
				RunDir:    filepath.Join(dir, "runs", "running"),
				Status:    corerun.RunRunning,
				StartedAt: startedAt,
			},
			{
				ID:        "queued",
				Workflow:  "noop",
				RunDir:    filepath.Join(dir, "runs", "queued"),
				Status:    corerun.RunQueued,
				StartedAt: startedAt.Add(-time.Minute),
				QueuedAt:  startedAt.Add(-time.Minute),
			},
			{
				ID:        "paused",
				Workflow:  "noop",
				RunDir:    filepath.Join(dir, "runs", "paused"),
				Status:    corerun.RunPaused,
				StartedAt: startedAt,
			},
			{
				ID:        "approval",
				Workflow:  "noop",
				RunDir:    filepath.Join(dir, "runs", "approval"),
				Status:    corerun.RunWaitingApproval,
				StartedAt: startedAt,
			},
			{
				ID:        "created",
				Workflow:  "noop",
				RunDir:    filepath.Join(dir, "runs", "created"),
				Status:    corerun.RunCreated,
				StartedAt: startedAt,
			},
		}}
		loadedManager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, loadedStore)
		loadedRunning, ok := loadedManager.WorkflowStatus("running")
		if !ok || loadedRunning.Status != corerun.RunFailed || loadedRunning.FailureReason != "daemon_restarted" {
			t.Fatalf("expected running run to be marked failed after restart, got %#v %v", loadedRunning, ok)
		}
		if _, ok := loadedManager.WorkflowStatus("paused"); !ok {
			t.Fatal("expected paused run to remain loaded")
		}
		if _, ok := loadedManager.WorkflowStatus("approval"); !ok {
			t.Fatal("expected approval run to remain loaded")
		}
		if _, ok := loadedManager.WorkflowStatus("created"); !ok {
			t.Fatal("expected created run to remain loaded")
		}
		if _, ok := loadedManager.WorkflowStatus("queued"); !ok {
			t.Fatal("expected queued run to remain loaded")
		}

		errManager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, &failingRunStore{loadErr: errors.New("boom")})
		if len(errManager.records) != 0 {
			t.Fatalf("expected failing store to leave manager empty, got %#v", errManager.records)
		}
	})

	t.Run("resume branches that delete the record during promotion", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		deletingAdder := &deletingServiceAdder{}
		manager := newCoverageManager(t, dir, 1, deletingAdder, nil)
		manager.cfg.MaxConcurrentRuns = 1

		if _, err := manager.startResumedService("missing", &RunWorkflowRequest{
			WorkflowRef: "noop",
			WorkingDir:  dir,
		}); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing record to fail resumed service start, got %v", err)
		}

		paused := WorkflowRun{
			ID:        "resume-delete",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "run-resume-delete"),
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, paused, nil)
		if _, err := manager.ResumeWorkflow("resume-delete"); err != nil {
			t.Fatal(err)
		}
		if len(deletingAdder.services) != 1 {
			t.Fatalf("expected resume service to be added, got %d", len(deletingAdder.services))
		}
	})

	t.Run("finish and refresh branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)
		runDir := filepath.Join(dir, "run-finish")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "plan.json"), map[string]any{"order": []string{"alpha", "beta"}})
		writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "finish",
			Status:    corerun.RunRunning,
			StartedAt: time.Now().Add(-time.Minute),
			Approval:  &corerun.ApprovalCheckpoint{NodeID: "alpha", Message: "review"},
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
			},
		})
		writeTextFixture(t, filepath.Join(runDir, "events.jsonl"), strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"finish","type":"run.pausing","node_id":"alpha","data":{"reason":"manual"}}`,
			`{"ts":"2026-01-01T00:00:01Z","run_id":"finish","type":"run.paused","data":{"reason":"manual"}}`,
			`{"ts":"2026-01-01T00:00:02Z","run_id":"finish","type":"run.wait_approval","node_id":"alpha","data":{"message":"review","node_id":"alpha"}}`,
			`{"ts":"2026-01-01T00:00:03Z","run_id":"finish","type":"run.failed","data":{"status":"failed"}}`,
		}, "\n")+"\n")
		run := WorkflowRun{
			ID:        "finish",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
				Vars:        map[string]any{"secret": "value"},
			},
		}
		addRunRecord(manager, run, nil)

		progress, err := loadProgress(runDir)
		if err != nil {
			t.Fatal(err)
		}
		if !progress.Paused || !progress.ApprovalPending || progress.ApprovalNodeID != "alpha" {
			t.Fatalf("expected progress to reflect checkpoint and events, got %#v", progress)
		}
		if progress.TerminalError != "failed" {
			t.Fatalf("expected terminal error to be extracted, got %#v", progress)
		}

		refreshed := manager.refreshRun(run, false)
		if refreshed.Status != corerun.RunWaitingApproval || refreshed.ApprovalMessage != "review" || refreshed.ApprovalNodeID != "alpha" {
			t.Fatalf("expected refreshRun to surface approval state, got %#v", refreshed)
		}
		failedRefresh := manager.refreshRun(WorkflowRun{ID: "failed", RunDir: runDir, Status: corerun.RunFailed}, false)
		if failedRefresh.FailureReason == "" {
			t.Fatalf("expected failed run to derive failure reason, got %#v", failedRefresh)
		}

		manager.mu.Lock()
		manager.records["finish"].run.Status = corerun.RunRunning
		manager.mu.Unlock()
		manager.finish("finish", runworkflow.RunResult{
			RunDir: runDir,
			Status: corerun.RunPaused,
			Summary: corerun.Summary{
				Nodes: map[string]corerun.NodeResult{
					"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
					"beta":  {NodeID: "beta", Status: corerun.NodePending},
				},
			},
		}, nil)
		got, ok := manager.workflowRunSnapshot("finish")
		if !ok || got.Status != corerun.RunPaused || got.PauseReason == "" {
			t.Fatalf("expected paused finish result, got %#v %v", got, ok)
		}

		manager.finish("finish", runworkflow.RunResult{
			RunDir: runDir,
			Status: corerun.RunWaitingApproval,
			Summary: corerun.Summary{
				Nodes: map[string]corerun.NodeResult{
					"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
				},
			},
			ApprovalNodeID:  "alpha",
			ApprovalMessage: "review",
		}, nil)
		got, ok = manager.workflowRunSnapshot("finish")
		if !ok || got.Status != corerun.RunWaitingApproval || got.ApprovalNodeID != "alpha" || got.ApprovalMessage != "review" {
			t.Fatalf("expected waiting approval finish result, got %#v %v", got, ok)
		}

		manager.mu.Lock()
		manager.records["finish"].run.Status = corerun.RunCancelled
		manager.mu.Unlock()
		manager.finish("finish", runworkflow.RunResult{
			RunDir: runDir,
			Status: corerun.RunSuccess,
			Summary: corerun.Summary{
				Nodes: map[string]corerun.NodeResult{
					"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
					"beta":  {NodeID: "beta", Status: corerun.NodeSuccess},
				},
			},
		}, context.Canceled)
		got, _ = manager.workflowRunSnapshot("finish")
		if got.Status != corerun.RunCancelled {
			t.Fatalf("expected cancelled finish result when run is already cancelled, got %#v", got)
		}

		manager.mu.Lock()
		manager.records["finish"].run.Status = corerun.RunRunning
		manager.mu.Unlock()
		manager.finish("finish", runworkflow.RunResult{
			RunDir: runDir,
			Status: "",
			Summary: corerun.Summary{
				Nodes: map[string]corerun.NodeResult{
					"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
				},
			},
		}, errors.New("boom"))
		got, _ = manager.workflowRunSnapshot("finish")
		if got.Status != corerun.RunFailed || got.Error == "" {
			t.Fatalf("expected finish error path to fail the run, got %#v", got)
		}
	})
}

func TestManagerFilesystemErrorBranches(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	protectedRunDir := filepath.Join(dir, "protected-run")
	protectedEventsDir := filepath.Join(protectedRunDir, "events.jsonl")
	if err := os.MkdirAll(protectedEventsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(protectedEventsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(protectedEventsDir, 0o755)
	})
	addRunRecord(manager, WorkflowRun{
		ID:        "protected",
		Workflow:  "noop",
		RunDir:    protectedRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	if _, err := manager.WorkflowLogs("protected"); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected permission error for workflow logs, got %v", err)
	}
	if _, err := manager.WorkflowEvents("protected", 0, 1); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected permission error for workflow events, got %v", err)
	}

	artifactRunDir := filepath.Join(dir, "artifact-no-index")
	if err := os.MkdirAll(filepath.Join(artifactRunDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(artifactRunDir, "artifacts", "text.txt"), "hello")
	addRunRecord(manager, WorkflowRun{
		ID:        "artifact-no-index",
		Workflow:  "noop",
		RunDir:    artifactRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	artifacts, err := manager.WorkflowArtifacts("artifact-no-index")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Artifacts) != 1 {
		t.Fatalf("expected fallback scanner to find one artifact, got %#v", artifacts.Artifacts)
	}
	if _, err := manager.WorkflowArtifactPath("artifact-no-index", "text.txt"); err == nil || !strings.Contains(err.Error(), "artifact index not available") {
		t.Fatalf("expected missing artifact index error, got %v", err)
	}
	artifact, err := manager.WorkflowArtifact("artifact-no-index", "text.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !artifact.IsText || artifact.Encoding != "text" {
		t.Fatalf("expected fallback artifact to be treated as text, got %#v", artifact)
	}

	symlinkRunDir := filepath.Join(dir, "artifact-symlink")
	if err := os.MkdirAll(filepath.Join(symlinkRunDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(symlinkRunDir, "artifacts", "target.txt"), "hello")
	if err := os.Symlink("target.txt", filepath.Join(symlinkRunDir, "artifacts", "link.txt")); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(symlinkRunDir, "artifacts", "index.json"), map[string]corerun.Artifact{
		"link": {
			ID:           "link",
			RunID:        "artifact-symlink",
			Name:         "link.txt",
			RelativePath: "link.txt",
			MediaType:    "text/plain",
			CreatedAt:    time.Now(),
		},
	})
	addRunRecord(manager, WorkflowRun{
		ID:        "artifact-symlink",
		Workflow:  "noop",
		RunDir:    symlinkRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	if _, err := manager.WorkflowArtifact("artifact-symlink", "link"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
	if _, err := manager.WorkflowArtifact("artifact-symlink", "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing indexed artifact to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowArtifactPath("artifact-symlink", "link"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink path rejection, got %v", err)
	}

	nodesRunDir := filepath.Join(dir, "nodes-run")
	if err := os.MkdirAll(filepath.Join(nodesRunDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(nodesRunDir, "nodes", "alpha", "2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(nodesRunDir, "nodes", "beta", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(nodesRunDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
		NodeID:     "alpha",
		InstanceID: "1",
		Status:     corerun.NodeSuccess,
		Output:     "secret",
		Attempts:   1,
	})
	writeTextFixture(t, filepath.Join(nodesRunDir, "nodes", "alpha", "2", "result.json"), "{")
	if err := os.Symlink("../alpha/1/result.json", filepath.Join(nodesRunDir, "nodes", "beta", "1", "result.json")); err != nil {
		t.Fatal(err)
	}
	addRunRecord(manager, WorkflowRun{
		ID:        "nodes-run",
		Workflow:  "noop",
		RunDir:    nodesRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
		Request: &RunWorkflowRequest{
			WorkflowRef: "noop",
			WorkingDir:  dir,
			Vars:        map[string]any{"secret": "secret"},
		},
	}, nil)
	nodes, err := manager.WorkflowNodes("nodes-run")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Nodes) != 1 {
		t.Fatalf("expected invalid and symlinked node results to be skipped, got %#v", nodes.Nodes)
	}
	node, err := manager.WorkflowNode("nodes-run", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if len(node.Instances) != 1 {
		t.Fatalf("expected one valid alpha node instance, got %#v", node.Instances)
	}
	if _, err := manager.WorkflowNode("nodes-run", "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing node to return not exist, got %v", err)
	}

	timelineRunDir := filepath.Join(dir, "timeline-run")
	if err := os.MkdirAll(timelineRunDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(timelineRunDir, "events.jsonl"), strings.Join([]string{
		`{"ts":"2026-01-01T00:00:00Z","run_id":"timeline","type":"node.started","node_id":"alpha"}`,
		`{"ts":"2026-01-01T00:00:01Z","run_id":"timeline","type":"node.completed","node_id":"alpha"}`,
	}, "\n")+"\n")
	addRunRecord(manager, WorkflowRun{
		ID:        "timeline-run",
		Workflow:  "noop",
		RunDir:    timelineRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
		Request: &RunWorkflowRequest{
			WorkflowRef: "noop",
			WorkingDir:  dir,
		},
	}, nil)
	timeline, err := manager.WorkflowTimeline("timeline-run", 99, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(timeline.Entries) != 0 || timeline.NextCursor != 2 {
		t.Fatalf("expected cursor beyond total to clamp to the end, got %#v", timeline)
	}
	if _, err := manager.WorkflowTimeline("timeline-run", -1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.WorkflowTimeline("timeline-run", 0, maxEventLimit+1); err != nil {
		t.Fatal(err)
	}

	summaryRunDir := filepath.Join(dir, "summary-run")
	if err := os.MkdirAll(summaryRunDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(summaryRunDir, "summary.json"), corerun.Summary{
		Workflow:  "noop",
		StartedAt: time.Now().Add(-time.Minute),
	})
	addRunRecord(manager, WorkflowRun{
		ID:        "summary-run",
		Workflow:  "noop",
		RunDir:    summaryRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	summary, err := manager.WorkflowSummary("summary-run")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Summary.Workflow != "noop" {
		t.Fatalf("expected workflow summary to be loaded, got %#v", summary)
	}
}

func TestManagerMissingAndFallbackBranches(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	logsRunDir := filepath.Join(dir, "logs-missing")
	if err := os.MkdirAll(logsRunDir, 0o755); err != nil {
		t.Fatal(err)
	}
	addRunRecord(manager, WorkflowRun{
		ID:        "logs-missing",
		Workflow:  "noop",
		RunDir:    logsRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	logs, err := manager.WorkflowLogs("logs-missing")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatalf("expected missing workflow logs file to return empty slice, got %#v", logs)
	}
	events, err := manager.WorkflowEvents("logs-missing", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(events.Events) != 0 {
		t.Fatalf("expected missing workflow events file to return empty slice, got %#v", events)
	}
	if _, err := manager.WorkflowEvents("logs-missing", -1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.WorkflowEvents("logs-missing", 0, maxEventLimit+1); err != nil {
		t.Fatal(err)
	}

	if _, err := manager.WorkflowLogs("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow logs to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowEvents("missing", 0, 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow events to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowArtifacts("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow artifacts to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowArtifact("missing", "artifact"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow artifact to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowArtifactPath("missing", "artifact"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow artifact path to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowNodes("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow nodes to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowNode("missing", "node"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow node to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowSummary("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow summary to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowTimeline("missing", 0, 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow timeline to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowInspect("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow inspect to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowPlan("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing workflow plan to return not exist, got %v", err)
	}

	noIndexRunDir := filepath.Join(dir, "no-index-run")
	if err := os.MkdirAll(filepath.Join(noIndexRunDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(noIndexRunDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(noIndexRunDir, "nodes", "alpha", "2"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(noIndexRunDir, "artifacts", "text.txt"), "hello")
	writeTextFixture(t, filepath.Join(noIndexRunDir, "artifacts", "binary.bin"), string([]byte{0x00, 0x01}))
	writeJSONFixture(t, filepath.Join(noIndexRunDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
		NodeID:     "alpha",
		InstanceID: "1",
		Status:     corerun.NodeSuccess,
		Output:     "secret",
	})
	writeTextFixture(t, filepath.Join(noIndexRunDir, "nodes", "alpha", "2", "result.json"), "{")
	addRunRecord(manager, WorkflowRun{
		ID:        "no-index",
		Workflow:  "noop",
		RunDir:    noIndexRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
		Request: &RunWorkflowRequest{
			WorkflowRef: "noop",
			WorkingDir:  dir,
			Vars:        map[string]any{"secret": "secret"},
		},
	}, nil)
	artifacts, err := manager.WorkflowArtifacts("no-index")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Artifacts) != 2 {
		t.Fatalf("expected fallback artifacts to be discovered, got %#v", artifacts.Artifacts)
	}
	artifact, err := manager.WorkflowArtifact("no-index", "text.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !artifact.IsText {
		t.Fatalf("expected fallback text artifact to be read inline, got %#v", artifact)
	}
	binaryArtifact, err := manager.WorkflowArtifact("no-index", "binary.bin")
	if err != nil {
		t.Fatal(err)
	}
	if binaryArtifact.Encoding != "base64" || binaryArtifact.IsText {
		t.Fatalf("expected binary fallback artifact to use base64 encoding, got %#v", binaryArtifact)
	}
	if _, err := manager.WorkflowArtifact("no-index", "missing.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing artifact to return not exist, got %v", err)
	}
	if _, err := manager.WorkflowArtifactPath("no-index", "text.txt"); err == nil || !strings.Contains(err.Error(), "artifact index not available") {
		t.Fatalf("expected missing index path error, got %v", err)
	}
	if _, err := manager.WorkflowArtifactPath("no-index", "missing.txt"); err == nil || !strings.Contains(err.Error(), "artifact index not available") {
		t.Fatalf("expected missing artifact path to report missing index, got %v", err)
	}
	if _, err := manager.WorkflowArtifactPath("artifact-symlink", "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing indexed artifact path to return not exist, got %v", err)
	}
	nodes, err := manager.WorkflowNodes("no-index")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Nodes) != 1 {
		t.Fatalf("expected invalid node result to be skipped, got %#v", nodes.Nodes)
	}

	manager.mu.Lock()
	manager.records["queued-sort"] = &runRecord{run: WorkflowRun{ID: "queued-sort", Workflow: "noop", Status: corerun.RunQueued, Priority: 1, StartedAt: time.Unix(0, 0), QueuedAt: time.Unix(0, 0)}}
	manager.records["queued-sort-2"] = &runRecord{run: WorkflowRun{ID: "queued-sort-2", Workflow: "noop", Status: corerun.RunQueued, Priority: 1, StartedAt: time.Unix(0, 0), QueuedAt: time.Unix(0, 0)}}
	manager.queue = []string{"queued-sort-2", "queued-sort"}
	manager.sortQueueLocked()
	manager.mu.Unlock()
	if got := manager.queue; len(got) != 2 {
		t.Fatalf("expected queue entries to remain present, got %#v", got)
	}

	manager.finish("queued-sort", runworkflow.RunResult{
		RunDir: noIndexRunDir,
		Status: corerun.RunSuccess,
		Summary: corerun.Summary{
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
			},
		},
	}, nil)
	if got, ok := manager.workflowRunSnapshot("queued-sort"); !ok || got.Status != corerun.RunSuccess {
		t.Fatalf("expected successful finish result, got %#v %v", got, ok)
	}
}

func TestManagerHelperMatrices(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	run := WorkflowRun{
		ID:       "apply",
		Workflow: "noop",
		RunDir:   filepath.Join(dir, "apply"),
		Status:   corerun.RunRunning,
	}
	applied := manager.refreshRun(run, false)
	if applied.Status != corerun.RunRunning {
		t.Fatalf("expected missing progress to leave run unchanged, got %#v", applied)
	}

	applyProgress(&run, corerun.Summary{
		Nodes: map[string]corerun.NodeResult{
			"cancelled": {NodeID: "cancelled", Status: corerun.NodeCancelled},
			"failed":    {NodeID: "failed", Status: corerun.NodeFailed},
			"pending":   {NodeID: "pending", Status: corerun.NodePending},
			"skipped":   {NodeID: "skipped", Status: corerun.NodeSkipped},
			"success":   {NodeID: "success", Status: corerun.NodeSuccess},
			"timeout":   {NodeID: "timeout", Status: corerun.NodeTimeout},
		},
	})
	if run.CurrentStep != "pending" || len(run.CompletedSteps) != 5 || len(run.PendingSteps) != 1 {
		t.Fatalf("expected applyProgress to split completed and pending nodes, got %#v", run)
	}

	if _, err := loadProgress(""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected empty run dir to return not exist, got %v", err)
	}

	progressDir := filepath.Join(dir, "progress")
	if err := os.MkdirAll(progressDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(progressDir, "plan.json"), map[string]any{"order": []string{"alpha", "beta"}})
	writeJSONFixture(t, filepath.Join(progressDir, "checkpoint.json"), corerun.Checkpoint{
		Status: corerun.RunWaitingApproval,
		Approval: &corerun.ApprovalCheckpoint{
			NodeID:  "alpha",
			Message: "review",
		},
	})
	writeTextFixture(t, filepath.Join(progressDir, "events.jsonl"), strings.Join([]string{
		`{"ts":"2026-01-01T00:00:00Z","run_id":"apply","type":"run.pausing","node_id":"alpha","data":{"reason":"manual"}}`,
		`{"ts":"2026-01-01T00:00:01Z","run_id":"apply","type":"run.paused","data":{"reason":"manual"}}`,
		`{"ts":"2026-01-01T00:00:02Z","run_id":"apply","type":"run.wait_approval","node_id":"alpha","data":{"message":"review","node_id":"alpha"}}`,
		`{"ts":"2026-01-01T00:00:03Z","run_id":"apply","type":"run.failed","data":{"status":"failed"}}`,
	}, "\n")+"\n")
	progress, err := loadProgress(progressDir)
	if err != nil {
		t.Fatal(err)
	}
	if !progress.Paused || !progress.ApprovalPending || progress.ApprovalNodeID != "alpha" || progress.PauseReason != "manual" {
		t.Fatalf("expected progress state to be populated from checkpoint and events, got %#v", progress)
	}
	if progress.TerminalError != "failed" {
		t.Fatalf("expected terminal error to be extracted, got %#v", progress)
	}

	if _, err := manager.loadRunSummary(WorkflowRun{}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected empty run dir summary lookup to fail, got %v", err)
	}
	maskedSummaryDir := filepath.Join(dir, "masked-summary")
	if err := os.MkdirAll(maskedSummaryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(maskedSummaryDir, "summary.json"), corerun.Summary{
		Workflow:   "noop",
		StartedAt:  time.Now().Add(-time.Minute),
		FirstError: "secret",
	})
	maskedSummary, err := manager.loadRunSummary(WorkflowRun{
		RunDir: maskedSummaryDir,
		Request: &RunWorkflowRequest{
			Vars: map[string]any{"secret": "secret"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if maskedSummary.FirstError == "secret" {
		t.Fatalf("expected summary masker to redact secrets, got %#v", maskedSummary)
	}
	if _, err := manager.loadRunTimeline(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("expected missing timeline file to be ignored, got %v", err)
	}
	if _, err := manager.loadRunAgentUsage(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("expected missing agent usage file to be ignored, got %v", err)
	}
	if _, _, err := manager.loadRunDiagnostics(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("expected missing diagnostics to be ignored, got %v", err)
	}

	protectedNodesDir := filepath.Join(dir, "protected-nodes")
	if err := os.MkdirAll(filepath.Join(protectedNodesDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(protectedNodesDir, "nodes", "alpha", "1"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(protectedNodesDir, "nodes", "alpha", "1"), 0o755)
	})
	if count, err := manager.countNodeResults(protectedNodesDir); err == nil && count != 0 {
		t.Fatalf("expected protected node directory to not produce counts, got %d", count)
	}

	noIndexDir := filepath.Join(dir, "count-artifacts")
	if err := os.MkdirAll(filepath.Join(noIndexDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(noIndexDir, "artifacts", "one.txt"), "one")
	writeTextFixture(t, filepath.Join(noIndexDir, "artifacts", "two.txt"), "two")
	if count, err := manager.countArtifacts(noIndexDir); err != nil || count != 2 {
		t.Fatalf("expected artifact counting to fall back to filesystem, got %d %v", count, err)
	}
	if count, err := manager.countArtifacts(filepath.Join(dir, "missing-count-artifacts")); err != nil || count != 0 {
		t.Fatalf("expected missing artifacts directory to count as zero, got %d %v", count, err)
	}

	manager.mu.Lock()
	manager.records["finish-success"] = &runRecord{run: WorkflowRun{ID: "finish-success", Workflow: "noop", RunDir: filepath.Join(dir, "finish-success"), Status: corerun.RunRunning, StartedAt: time.Now()}}
	manager.mu.Unlock()
	manager.finish("finish-success", runworkflow.RunResult{
		RunDir: filepath.Join(dir, "finish-success"),
		Status: corerun.RunSuccess,
		Summary: corerun.Summary{
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
			},
		},
	}, nil)
	got, ok := manager.workflowRunSnapshot("finish-success")
	if !ok || got.Status != corerun.RunSuccess || got.Error != "" {
		t.Fatalf("expected successful finish path, got %#v %v", got, ok)
	}
}
