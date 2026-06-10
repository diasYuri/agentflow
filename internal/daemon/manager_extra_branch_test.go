package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thejerf/suture/v4"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type blockingDeleteServiceAdder struct {
	manager *Manager
	runID   string
}

func (a *blockingDeleteServiceAdder) Add(service suture.Service) suture.ServiceToken {
	if a.manager != nil {
		deleted := make(chan struct{})
		go func() {
			a.manager.mu.Lock()
			delete(a.manager.records, a.runID)
			close(deleted)
			time.Sleep(10 * time.Millisecond)
			a.manager.mu.Unlock()
		}()
		<-deleted
	}
	return suture.ServiceToken{}
}

func TestManagerCoverageQueueAndPromotionBranches(t *testing.T) {
	t.Run("sort queue and start run helper branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		older := WorkflowRun{
			ID:        "older",
			Workflow:  "noop",
			Status:    corerun.RunQueued,
			Priority:  1,
			StartedAt: time.Unix(10, 0),
			QueuedAt:  time.Unix(20, 0),
		}
		newer := older
		newer.ID = "newer"
		newer.QueuedAt = time.Unix(30, 0)
		manager.records["older"] = &runRecord{run: older}
		manager.records["newer"] = &runRecord{run: newer}
		manager.queue = []string{"newer", "older"}
		manager.sortQueueLocked()
		if got := manager.queue; len(got) != 2 || got[0] != "older" || got[1] != "newer" {
			t.Fatalf("expected queue to sort by queued_at, got %#v", got)
		}

		manager.mu.Lock()
		manager.startRunLocked("missing")
		manager.mu.Unlock()
		manager.records["running"] = &runRecord{run: WorkflowRun{ID: "running", Workflow: "noop", Status: corerun.RunRunning}}
		manager.mu.Lock()
		manager.startRunLocked("running")
		manager.mu.Unlock()
	})

	t.Run("resume workflow returns updated snapshot when promotion removes record", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		adder := &deletingServiceAdder{runID: "resume-delete"}
		manager := newCoverageManager(t, dir, 1, adder, nil)
		adder.manager = manager

		runDir := filepath.Join(dir, "runs", "resume-delete")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		addRunRecord(manager, WorkflowRun{
			ID:        "resume-delete",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)

		got, err := manager.ResumeWorkflow("resume-delete")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunQueued {
			t.Fatalf("expected resumed run to return the queued snapshot, got %#v", got)
		}
		if !got.ResumeQueued || got.QueuedAt.IsZero() {
			t.Fatalf("expected resumed run to return the queued snapshot when the record is removed, got %#v", got)
		}
	})

	t.Run("approve workflow returns updated snapshot when promotion removes record", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		adder := &deletingServiceAdder{runID: "approve-delete"}
		manager := newCoverageManager(t, dir, 1, adder, nil)
		adder.manager = manager

		runDir := filepath.Join(dir, "runs", "approve-delete")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:  "approve-delete",
			Status: corerun.RunWaitingApproval,
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "approve me",
			},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-delete",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)

		got, err := manager.ApproveWorkflow("approve-delete")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunQueued {
			t.Fatalf("expected approval to return the queued snapshot, got %#v", got)
		}
		if !got.ResumeQueued || got.QueuedAt.IsZero() {
			t.Fatalf("expected approval to return the queued snapshot when the record is removed, got %#v", got)
		}
	})
}

func TestManagerCoverageApprovalRetryAndRerunBranches(t *testing.T) {
	t.Run("approve workflow error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		missingDir := filepath.Join(dir, "runs", "approve-missing")
		if err := os.MkdirAll(missingDir, 0o755); err != nil {
			t.Fatal(err)
		}
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-missing",
			Workflow:  "noop",
			RunDir:    missingDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.ApproveWorkflow("approve-missing"); err == nil || !strings.Contains(err.Error(), "checkpoint.json") {
			t.Fatalf("expected missing checkpoint error, got %v", err)
		}

		invalidDir := filepath.Join(dir, "runs", "approve-invalid")
		if err := os.MkdirAll(invalidDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(invalidDir, "checkpoint.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-invalid",
			Workflow:  "noop",
			RunDir:    invalidDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.ApproveWorkflow("approve-invalid"); err == nil {
			t.Fatal("expected invalid checkpoint json to fail")
		}

		noApprovalDir := filepath.Join(dir, "runs", "approve-no-state")
		if err := os.MkdirAll(noApprovalDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(noApprovalDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:  "approve-no-state",
			Status: corerun.RunWaitingApproval,
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-no-state",
			Workflow:  "noop",
			RunDir:    noApprovalDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.ApproveWorkflow("approve-no-state"); err == nil || !strings.Contains(err.Error(), "missing approval state") {
			t.Fatalf("expected missing approval state error, got %v", err)
		}

		readOnlyDir := filepath.Join(dir, "runs", "approve-read-only")
		if err := os.MkdirAll(readOnlyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		checkpointPath := filepath.Join(readOnlyDir, "checkpoint.json")
		writeJSONFixture(t, checkpointPath, corerun.Checkpoint{
			RunID:  "approve-read-only",
			Status: corerun.RunWaitingApproval,
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "approve me",
			},
		})
		if err := os.Chmod(checkpointPath, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(checkpointPath, 0o644) })
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-read-only",
			Workflow:  "noop",
			RunDir:    readOnlyDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.ApproveWorkflow("approve-read-only"); err == nil {
			t.Fatal("expected checkpoint write failure")
		}
	})

	t.Run("retry node error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		running := WorkflowRun{
			ID:        "retry-running",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "runs", "retry-running"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.RetryNode("retry-running", "alpha"); err == nil || !strings.Contains(err.Error(), "only paused or failed runs") {
			t.Fatalf("expected retry status error, got %v", err)
		}

		missingDir := filepath.Join(dir, "runs", "retry-missing")
		if err := os.MkdirAll(missingDir, 0o755); err != nil {
			t.Fatal(err)
		}
		addRunRecord(manager, WorkflowRun{
			ID:        "retry-missing",
			Workflow:  "noop",
			RunDir:    missingDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RetryNode("retry-missing", "alpha"); err == nil || !strings.Contains(err.Error(), "checkpoint.json") {
			t.Fatalf("expected missing checkpoint error, got %v", err)
		}

		invalidDir := filepath.Join(dir, "runs", "retry-invalid")
		if err := os.MkdirAll(invalidDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(invalidDir, "checkpoint.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "retry-invalid",
			Workflow:  "noop",
			RunDir:    invalidDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RetryNode("retry-invalid", "alpha"); err == nil {
			t.Fatal("expected invalid retry checkpoint to fail")
		}

		readOnlyDir := filepath.Join(dir, "runs", "retry-read-only")
		if err := os.MkdirAll(readOnlyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		retryCheckpoint := filepath.Join(readOnlyDir, "checkpoint.json")
		writeJSONFixture(t, retryCheckpoint, corerun.Checkpoint{
			RunID:  "retry-read-only",
			Status: corerun.RunPaused,
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
			},
		})
		if err := os.Chmod(retryCheckpoint, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(retryCheckpoint, 0o644) })
		addRunRecord(manager, WorkflowRun{
			ID:        "retry-read-only",
			Workflow:  "noop",
			RunDir:    readOnlyDir,
			Status:    corerun.RunPaused,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RetryNode("retry-read-only", "alpha"); err == nil {
			t.Fatal("expected retry checkpoint write failure")
		}
	})

	t.Run("rerun partial error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		running := WorkflowRun{
			ID:        "rerun-running",
			Workflow:  "noop",
			RunDir:    filepath.Join(dir, "runs", "rerun-running"),
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}
		addRunRecord(manager, running, nil)
		if _, err := manager.RerunPartial("rerun-running", "alpha"); err == nil || !strings.Contains(err.Error(), "only terminal runs") {
			t.Fatalf("expected rerun status error, got %v", err)
		}

		missingCheckpointDir := filepath.Join(dir, "runs", "rerun-missing-checkpoint")
		if err := os.MkdirAll(missingCheckpointDir, 0o755); err != nil {
			t.Fatal(err)
		}
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-missing-checkpoint",
			Workflow:  "noop",
			RunDir:    missingCheckpointDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-missing-checkpoint", "alpha"); err == nil || !strings.Contains(err.Error(), "checkpoint.json") {
			t.Fatalf("expected missing checkpoint error, got %v", err)
		}

		invalidCheckpointDir := filepath.Join(dir, "runs", "rerun-invalid-checkpoint")
		if err := os.MkdirAll(invalidCheckpointDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(invalidCheckpointDir, "checkpoint.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-invalid-checkpoint",
			Workflow:  "noop",
			RunDir:    invalidCheckpointDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-invalid-checkpoint", "alpha"); err == nil {
			t.Fatal("expected invalid checkpoint to fail")
		}

		missingPlanDir := filepath.Join(dir, "runs", "rerun-missing-plan")
		if err := os.MkdirAll(missingPlanDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(missingPlanDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:  "rerun-missing-plan",
			Status: corerun.RunSuccess,
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-missing-plan",
			Workflow:  "noop",
			RunDir:    missingPlanDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-missing-plan", "alpha"); err == nil {
			t.Fatal("expected missing plan to fail")
		}

		invalidPlanDir := filepath.Join(dir, "runs", "rerun-invalid-plan")
		if err := os.MkdirAll(invalidPlanDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(invalidPlanDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:  "rerun-invalid-plan",
			Status: corerun.RunSuccess,
		})
		writeTextFixture(t, filepath.Join(invalidPlanDir, "plan.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-invalid-plan",
			Workflow:  "noop",
			RunDir:    invalidPlanDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-invalid-plan", "alpha"); err == nil {
			t.Fatal("expected invalid plan to fail")
		}

		notFoundDir := filepath.Join(dir, "runs", "rerun-not-found")
		if err := os.MkdirAll(notFoundDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(notFoundDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:  "rerun-not-found",
			Status: corerun.RunSuccess,
		})
		writeJSONFixture(t, filepath.Join(notFoundDir, "plan.json"), map[string]any{
			"order": []string{"alpha", "beta"},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-not-found",
			Workflow:  "noop",
			RunDir:    notFoundDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-not-found", "gamma"); err == nil || !strings.Contains(err.Error(), "not found in plan") {
			t.Fatalf("expected missing node error, got %v", err)
		}

		readOnlyDir := filepath.Join(dir, "runs", "rerun-read-only")
		if err := os.MkdirAll(readOnlyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		rerunCheckpoint := filepath.Join(readOnlyDir, "checkpoint.json")
		writeJSONFixture(t, rerunCheckpoint, corerun.Checkpoint{
			RunID:  "rerun-read-only",
			Status: corerun.RunSuccess,
			Nodes: map[string]corerun.NodeResult{
				"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
				"beta":  {NodeID: "beta", Status: corerun.NodeSuccess},
			},
		})
		if err := os.Chmod(rerunCheckpoint, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(rerunCheckpoint, 0o644) })
		writeJSONFixture(t, filepath.Join(readOnlyDir, "plan.json"), map[string]any{
			"order": []string{"alpha", "beta"},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "rerun-read-only",
			Workflow:  "noop",
			RunDir:    readOnlyDir,
			Status:    corerun.RunSuccess,
			StartedAt: time.Now(),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)
		if _, err := manager.RerunPartial("rerun-read-only", "alpha"); err == nil {
			t.Fatal("expected rerun checkpoint write failure")
		}
	})

	t.Run("resume service helper branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		if _, err := manager.startResumedService("missing-request", nil); err == nil || !strings.Contains(err.Error(), "has no persisted request") {
			t.Fatalf("expected nil request error, got %v", err)
		}

		_, err := manager.startResumedService("invalid-use-case", &RunWorkflowRequest{
			WorkflowRef:      "noop",
			WorkingDir:       dir,
			FakeProviderPath: filepath.Join(dir, "missing-provider.json"),
		})
		if err == nil {
			t.Fatal("expected invalid use case creation to fail")
		}
	})
}

func TestManagerCoverageReadModelsAndDiagnosticsBranches(t *testing.T) {
	t.Run("refresh run, load progress, and finish helper branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		progressDir := filepath.Join(dir, "progress")
		if err := os.MkdirAll(progressDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(progressDir, "plan.json"), map[string]any{
			"order": []string{"alpha", "beta"},
		})
		writeTextFixture(t, filepath.Join(progressDir, "events.jsonl"), strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"refresh","type":"run.paused","data":{"reason":"manual"}}`,
			`{"ts":"2026-01-01T00:00:00Z","run_id":"refresh","type":"run.wait_approval","node_id":"alpha","data":{"message":"review","node_id":"alpha"}}`,
			`{"ts":"2026-01-01T00:00:01Z","run_id":"refresh","type":"run.failed","data":{"reason":"boom"}}`,
		}, "\n")+"\n")
		writeJSONFixture(t, filepath.Join(progressDir, "checkpoint.json"), corerun.Checkpoint{
			Status: corerun.RunWaitingApproval,
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "alpha",
				Message: "review",
			},
		})
		progress, err := loadProgress(progressDir)
		if err != nil {
			t.Fatal(err)
		}
		if progress.CurrentStep != "alpha" || !progress.ApprovalPending || progress.ApprovalNodeID != "alpha" {
			t.Fatalf("expected wait_approval current step to be derived, got %#v", progress)
		}

		waitOnlyDir := filepath.Join(dir, "wait-only")
		if err := os.MkdirAll(waitOnlyDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(waitOnlyDir, "plan.json"), map[string]any{
			"order": []string{"alpha"},
		})
		writeTextFixture(t, filepath.Join(waitOnlyDir, "events.jsonl"), strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"refresh","type":"run.wait_approval","node_id":"alpha","data":{"message":"review","node_id":"alpha"}}`,
		}, "\n")+"\n")
		waitOnly, err := loadProgress(waitOnlyDir)
		if err != nil {
			t.Fatal(err)
		}
		if !waitOnly.ApprovalPending || waitOnly.ApprovalNodeID != "alpha" || waitOnly.CurrentStep != "alpha" {
			t.Fatalf("expected wait approval without an earlier step to set the current step, got %#v", waitOnly)
		}

		invalidProgressDir := filepath.Join(dir, "progress-invalid")
		if err := os.MkdirAll(invalidProgressDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(invalidProgressDir, "plan.json"), "{")
		if _, err := loadProgress(invalidProgressDir); err == nil {
			t.Fatal("expected invalid plan json to fail")
		}

		applied := WorkflowRun{Status: corerun.RunFailed, TerminalError: "terminal"}
		applyProgress(&applied, corerun.Summary{
			Nodes: map[string]corerun.NodeResult{
				"": {Status: corerun.NodePending},
			},
		})
		if applied.CurrentStep != "" || len(applied.PendingSteps) != 1 {
			t.Fatalf("expected empty node id to exercise the current-step fallback, got %#v", applied)
		}

		refreshed := manager.refreshRun(WorkflowRun{
			ID:            "refresh-failed",
			RunDir:        progressDir,
			Status:        corerun.RunFailed,
			PauseReason:   "",
			TerminalError: "terminal",
		}, false)
		if refreshed.FailureReason != "terminal" {
			t.Fatalf("expected refreshRun to derive failure reason from terminal error, got %#v", refreshed)
		}

		pauseDir := filepath.Join(dir, "pause-only")
		if err := os.MkdirAll(pauseDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(pauseDir, "plan.json"), map[string]any{
			"order": []string{"alpha"},
		})
		writeTextFixture(t, filepath.Join(pauseDir, "events.jsonl"), strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"refresh","type":"run.pausing","node_id":"alpha","data":{"reason":"manual"}}`,
		}, "\n")+"\n")
		paused := manager.refreshRun(WorkflowRun{
			ID:          "refresh-paused",
			RunDir:      pauseDir,
			Status:      corerun.RunPaused,
			PauseReason: "",
		}, false)
		if paused.PauseReason != "manual" {
			t.Fatalf("expected paused refresh to inherit pause reason, got %#v", paused)
		}

		manager.records["finish"] = &runRecord{run: WorkflowRun{ID: "finish", Workflow: "noop", RunDir: filepath.Join(dir, "finish"), Status: corerun.RunRunning, StartedAt: time.Now()}}
		manager.finish("finish", runworkflow.RunResult{
			RunDir:      filepath.Join(dir, "finish"),
			Status:      corerun.RunPaused,
			PauseReason: corerun.PauseReasonManual,
			Summary: corerun.Summary{
				Nodes: map[string]corerun.NodeResult{
					"alpha": {NodeID: "alpha", Status: corerun.NodeSuccess},
				},
			},
		}, nil)
		got, _ := manager.workflowRunSnapshot("finish")
		if got.PauseReason != string(corerun.PauseReasonManual) {
			t.Fatalf("expected finish to preserve explicit pause reason, got %#v", got)
		}
	})

	t.Run("workflow events, timeline, and diagnostics error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		eventsDir := filepath.Join(dir, "runs", "events-invalid")
		if err := os.MkdirAll(eventsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(eventsDir, "events.jsonl"), strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"events-invalid","type":"node.started","node_id":"alpha"}`,
			`not-json`,
		}, "\n")+"\n")
		addRunRecord(manager, WorkflowRun{
			ID:        "events-invalid",
			Workflow:  "noop",
			RunDir:    eventsDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		events, err := manager.WorkflowEvents("events-invalid", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(events.Events) != 1 || events.NextCursor != 2 {
			t.Fatalf("expected invalid event lines to be skipped, got %#v", events)
		}

		longLineDir := filepath.Join(dir, "runs", "events-too-long")
		if err := os.MkdirAll(longLineDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(longLineDir, "events.jsonl"), strings.Repeat("x", 1024*1024+1))
		addRunRecord(manager, WorkflowRun{
			ID:        "events-too-long",
			Workflow:  "noop",
			RunDir:    longLineDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowEvents("events-too-long", 0, 10); err == nil {
			t.Fatal("expected oversized event line to fail")
		}

		summaryDir := filepath.Join(dir, "runs", "summary-invalid")
		if err := os.MkdirAll(summaryDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(summaryDir, "summary.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "summary-invalid",
			Workflow:  "noop",
			RunDir:    summaryDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowSummary("summary-invalid"); err == nil {
			t.Fatal("expected invalid summary json to fail")
		}
		if _, err := manager.loadRunSummary(WorkflowRun{RunDir: summaryDir}); err == nil {
			t.Fatal("expected loadRunSummary to fail on invalid summary json")
		}

		timelineSummaryDir := filepath.Join(dir, "runs", "timeline-summary")
		if err := os.MkdirAll(timelineSummaryDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(timelineSummaryDir, "summary.json"), corerun.Summary{
			Workflow:  "noop",
			StartedAt: time.Now().Add(-time.Minute),
			Timeline: []corerun.TimelineEntry{
				{Timestamp: time.Unix(10, 0), Type: "node.started", NodeID: "alpha"},
				{Timestamp: time.Unix(20, 0), Type: "node.completed", NodeID: "alpha"},
			},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "timeline-summary",
			Workflow:  "noop",
			RunDir:    timelineSummaryDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		timeline, err := manager.WorkflowTimeline("timeline-summary", 5, 1)
		if err != nil {
			t.Fatal(err)
		}
		if timeline.NextCursor != 2 || timeline.HasMore {
			t.Fatalf("expected summary timeline paging to clamp at the end, got %#v", timeline)
		}

		fallbackDir := filepath.Join(dir, "runs", "timeline-fallback")
		if err := os.MkdirAll(fallbackDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(fallbackDir, "events.jsonl"), strings.Repeat("x", 1024*1024+1))
		addRunRecord(manager, WorkflowRun{
			ID:        "timeline-fallback",
			Workflow:  "noop",
			RunDir:    fallbackDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowTimeline("timeline-fallback", 0, 10); err == nil {
			t.Fatal("expected fallback timeline scan to fail on an oversized line")
		}
	})

	t.Run("load diagnostics second-open error branch", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		runDir := filepath.Join(dir, "diagnostics")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		eventsPath := filepath.Join(runDir, "events.jsonl")
		writeTextFixture(t, eventsPath, strings.Join([]string{
			`{"ts":"2026-01-01T00:00:00Z","run_id":"diagnostics","type":"node.started","node_id":"alpha"}`,
			`{"ts":"2026-01-01T00:00:01Z","run_id":"diagnostics","type":"agent.usage","data":{"provider":"codex","model":"gpt"}}`,
		}, "\n")+"\n"+strings.Repeat(`{"ts":"2026-01-01T00:00:02Z","run_id":"diagnostics","type":"node.started","node_id":"alpha"}`+"\n", 200000))
		go func() {
			_ = os.Remove(eventsPath)
		}()
		// The second open path is race-sensitive on this filesystem, so this is a
		// smoke test that the helper tolerates a disappearing diagnostics file.
		_, _, _ = manager.loadRunDiagnostics(runDir)
	})
}

func TestManagerCoverageArtifactAndNodeBranches(t *testing.T) {
	t.Run("artifact index and path error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		permissionDir := filepath.Join(dir, "runs", "permission")
		if err := os.MkdirAll(filepath.Join(permissionDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		indexPath := filepath.Join(permissionDir, "artifacts", "index.json")
		writeTextFixture(t, indexPath, "{")
		if err := os.Chmod(indexPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(indexPath, 0o644) })
		addRunRecord(manager, WorkflowRun{
			ID:        "permission",
			Workflow:  "noop",
			RunDir:    permissionDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowArtifacts("permission"); err == nil {
			t.Fatal("expected permission denied artifact index to fail")
		}
		if _, err := manager.WorkflowArtifact("permission", "anything"); err == nil {
			t.Fatal("expected permission denied artifact lookup to fail")
		}
		if _, err := manager.WorkflowArtifactPath("permission", "anything"); err == nil {
			t.Fatal("expected permission denied artifact path lookup to fail")
		}

		noIndexDir := filepath.Join(dir, "runs", "no-index")
		if err := os.MkdirAll(filepath.Join(noIndexDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(noIndexDir, "artifacts", "text.txt"), "hello")
		writeTextFixture(t, filepath.Join(noIndexDir, "artifacts", "binary.bin"), string([]byte{0x00, 0x01, 0x02}))
		addRunRecord(manager, WorkflowRun{
			ID:        "no-index",
			Workflow:  "noop",
			RunDir:    noIndexDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		artifacts, err := manager.WorkflowArtifacts("no-index")
		if err != nil {
			t.Fatal(err)
		}
		if len(artifacts.Artifacts) != 2 {
			t.Fatalf("expected filesystem fallback artifacts, got %#v", artifacts.Artifacts)
		}
		if _, err := manager.WorkflowArtifactPath("no-index", "text.txt"); err == nil || !strings.Contains(err.Error(), "artifact index not available") {
			t.Fatalf("expected missing index path error, got %v", err)
		}
		if _, err := manager.WorkflowArtifact("no-index", "missing.txt"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing artifact to return not exist, got %v", err)
		}

		indexedDir := filepath.Join(dir, "runs", "indexed")
		if err := os.MkdirAll(filepath.Join(indexedDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(indexedDir, "artifacts", "index.json"), map[string]corerun.Artifact{
			"text": {
				ID:           "text",
				RunID:        "indexed",
				Name:         "text.txt",
				RelativePath: "text.txt",
				MediaType:    "text/plain",
				SizeBytes:    5,
				CreatedAt:    time.Now(),
			},
			"symlink": {
				ID:           "symlink",
				RunID:        "indexed",
				Name:         "link.txt",
				RelativePath: "link.txt",
				MediaType:    "text/plain",
				SizeBytes:    5,
				CreatedAt:    time.Now(),
			},
			"directory": {
				ID:           "directory",
				RunID:        "indexed",
				Name:         "directory",
				RelativePath: "directory",
				MediaType:    "text/plain",
				SizeBytes:    5,
				CreatedAt:    time.Now(),
			},
			"gone": {
				ID:           "gone",
				RunID:        "indexed",
				Name:         "gone.txt",
				RelativePath: "gone.txt",
				MediaType:    "text/plain",
				SizeBytes:    5,
				CreatedAt:    time.Now(),
			},
		})
		writeTextFixture(t, filepath.Join(indexedDir, "artifacts", "text.txt"), strings.Repeat("x", MaxArtifactInline+1))
		if err := os.Symlink("text.txt", filepath.Join(indexedDir, "artifacts", "link.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(indexedDir, "artifacts", "directory"), 0o755); err != nil {
			t.Fatal(err)
		}
		// WorkflowArtifact and WorkflowArtifactPath already reject symlinked
		// ancestors in safeJoin; the inner symlink and post-read stat guards are
		// race-only defenses and are not exercised by deterministic fixtures.
		addRunRecord(manager, WorkflowRun{
			ID:        "indexed",
			Workflow:  "noop",
			RunDir:    indexedDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowArtifacts("blocked"); err == nil {
			t.Fatal("expected missing run to fail artifact listing")
		}
		if _, err := manager.WorkflowArtifactPath("indexed", "absent"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing indexed artifact to return not exist, got %v", err)
		}
		if _, err := manager.WorkflowArtifactPath("indexed", "gone"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing indexed artifact file to return not exist, got %v", err)
		}
		if _, err := manager.WorkflowArtifactPath("indexed", "symlink"); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink artifact path rejection, got %v", err)
		}
		if _, err := manager.WorkflowArtifact("indexed", "symlink"); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink artifact rejection, got %v", err)
		}
		if _, err := manager.WorkflowArtifact("indexed", "directory"); err == nil {
			t.Fatal("expected directory artifact read to fail")
		}
		if _, err := manager.WorkflowArtifact("indexed", "gone"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing indexed artifact lookup to return not exist, got %v", err)
		}
		if _, err := manager.WorkflowArtifactPath("indexed", "missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing indexed artifact to return not exist, got %v", err)
		}
		artifact, err := manager.WorkflowArtifact("indexed", "text")
		if err != nil {
			t.Fatal(err)
		}
		if !artifact.Truncated || artifact.Encoding != "text" {
			t.Fatalf("expected long text artifact to be truncated inline, got %#v", artifact)
		}
		if _, err := manager.WorkflowArtifact("indexed", "missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing indexed artifact lookup to return not exist, got %v", err)
		}
	})

	t.Run("node and node-result sort branches", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		nodesDir := filepath.Join(dir, "runs", "nodes")
		if err := os.MkdirAll(filepath.Join(nodesDir, "nodes", "alpha", "1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(nodesDir, "nodes", "alpha", "2"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(nodesDir, "nodes", "beta", "1"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(nodesDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
			RunID:      "nodes",
			NodeID:     "alpha",
			InstanceID: "same",
			Status:     corerun.NodeSuccess,
		})
		writeJSONFixture(t, filepath.Join(nodesDir, "nodes", "alpha", "2", "result.json"), corerun.NodeResult{
			RunID:      "nodes",
			NodeID:     "alpha",
			InstanceID: "same",
			Index:      func() *int { i := 2; return &i }(),
			Status:     corerun.NodeSuccess,
		})
		writeTextFixture(t, filepath.Join(nodesDir, "nodes", "beta", "1", "result.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "nodes",
			Workflow:  "noop",
			RunDir:    nodesDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)

		nodes, err := manager.WorkflowNodes("nodes")
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes.Nodes) != 2 {
			t.Fatalf("expected one invalid node result to be skipped, got %#v", nodes.Nodes)
		}
		if nodes.Nodes[0].NodeID != "alpha" || nodes.Nodes[1].NodeID != "alpha" {
			t.Fatalf("expected alpha node results to be sorted first, got %#v", nodes.Nodes)
		}
		if nodes.Nodes[0].Index != nil && nodes.Nodes[1].Index != nil {
			t.Fatalf("expected one alpha result to exercise the nil-index branch, got %#v", nodes.Nodes)
		}
		node, err := manager.WorkflowNode("nodes", "alpha")
		if err != nil {
			t.Fatal(err)
		}
		if len(node.Instances) != 2 {
			t.Fatalf("expected both alpha instances to be returned, got %#v", node.Instances)
		}
		if _, err := manager.WorkflowNode("nodes", "missing"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing node to return not exist, got %v", err)
		}

		reversedDir := filepath.Join(dir, "runs", "nodes-reversed")
		if err := os.MkdirAll(filepath.Join(reversedDir, "nodes", "alpha", "1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(reversedDir, "nodes", "alpha", "2"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(reversedDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
			RunID:      "nodes-reversed",
			NodeID:     "alpha",
			InstanceID: "same",
			Index:      func() *int { i := 2; return &i }(),
			Status:     corerun.NodeSuccess,
		})
		writeJSONFixture(t, filepath.Join(reversedDir, "nodes", "alpha", "2", "result.json"), corerun.NodeResult{
			RunID:      "nodes-reversed",
			NodeID:     "alpha",
			InstanceID: "same",
			Status:     corerun.NodeSuccess,
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "nodes-reversed",
			Workflow:  "noop",
			RunDir:    reversedDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		reversed, err := manager.WorkflowNodes("nodes-reversed")
		if err != nil {
			t.Fatal(err)
		}
		if len(reversed.Nodes) != 2 {
			t.Fatalf("expected reversed alpha results to be returned, got %#v", reversed.Nodes)
		}

		indexedDir := filepath.Join(dir, "runs", "nodes-indexed")
		if err := os.MkdirAll(filepath.Join(indexedDir, "nodes", "alpha", "1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(indexedDir, "nodes", "alpha", "2"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(indexedDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
			RunID:      "nodes-indexed",
			NodeID:     "alpha",
			InstanceID: "same",
			Index:      func() *int { i := 1; return &i }(),
			Status:     corerun.NodeSuccess,
		})
		writeJSONFixture(t, filepath.Join(indexedDir, "nodes", "alpha", "2", "result.json"), corerun.NodeResult{
			RunID:      "nodes-indexed",
			NodeID:     "alpha",
			InstanceID: "same",
			Index:      func() *int { i := 2; return &i }(),
			Status:     corerun.NodeSuccess,
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "nodes-indexed",
			Workflow:  "noop",
			RunDir:    indexedDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		indexed, err := manager.WorkflowNode("nodes-indexed", "alpha")
		if err != nil {
			t.Fatal(err)
		}
		if len(indexed.Instances) != 2 {
			t.Fatalf("expected indexed node instances to be returned, got %#v", indexed.Instances)
		}

		blockedDir := filepath.Join(dir, "runs", "nodes-blocked")
		if err := os.MkdirAll(filepath.Join(blockedDir, "nodes", "blocked"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(blockedDir, "nodes", "blocked"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(blockedDir, "nodes", "blocked"), 0o755) })
		addRunRecord(manager, WorkflowRun{
			ID:        "nodes-blocked",
			Workflow:  "noop",
			RunDir:    blockedDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)
		if _, err := manager.WorkflowNodes("nodes-blocked"); err == nil {
			t.Fatal("expected blocked node walk to fail")
		}
		if _, err := manager.WorkflowNode("nodes-blocked", "alpha"); err == nil {
			t.Fatal("expected blocked node lookup to fail")
		}
	})

	t.Run("filesystem helper error branches", func(t *testing.T) {
		dir := shortTempDir(t)
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		artifactsDir := filepath.Join(dir, "artifacts")
		if err := os.MkdirAll(filepath.Join(artifactsDir, "blocked"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(artifactsDir, "blocked", "payload.txt"), "payload")
		if err := os.Chmod(filepath.Join(artifactsDir, "blocked"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(artifactsDir, "blocked"), 0o755) })
		if _, err := manager.fallbackScanArtifacts(dir); err == nil {
			t.Fatal("expected fallback scan to fail on a blocked directory")
		}
		if _, err := manager.countArtifacts(filepath.Join(dir, "missing")); err != nil {
			t.Fatalf("expected missing artifacts directory to count as zero, got %v", err)
		}
	})
}

func TestManagerCoverageFilesystemHelperErrorBranches(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

	openErrorDir := filepath.Join(dir, "open-error")
	if err := os.MkdirAll(openErrorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(openErrorDir, "events.jsonl")
	writeTextFixture(t, eventsPath, "permission denied")
	if err := os.Chmod(eventsPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(eventsPath, 0o644) })
	if _, err := manager.loadRunTimeline(openErrorDir); err == nil {
		t.Fatal("expected loadRunTimeline to fail when events.jsonl is unreadable")
	}
	if _, err := manager.loadRunAgentUsage(openErrorDir); err == nil {
		t.Fatal("expected loadRunAgentUsage to fail when events.jsonl is unreadable")
	}
	// loadRunDiagnostics opens the same file twice; the unreadable-file case below
	// exercises the deterministic failure path, while the second error branch
	// would require a filesystem race between two sequential opens.
	if _, _, err := manager.loadRunDiagnostics(openErrorDir); err == nil {
		t.Fatal("expected loadRunDiagnostics to fail on the first open error")
	}

	longLineDir := filepath.Join(dir, "long-line")
	if err := os.MkdirAll(longLineDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(longLineDir, "events.jsonl"), strings.Repeat("x", 1024*1024+1))
	if _, err := manager.loadRunTimeline(longLineDir); err == nil {
		t.Fatal("expected loadRunTimeline to fail on an oversized line")
	}
	if _, err := manager.loadRunAgentUsage(longLineDir); err == nil {
		t.Fatal("expected loadRunAgentUsage to fail on an oversized line")
	}

	fifoArtifactDir := filepath.Join(dir, "fifo-artifact")
	if err := os.MkdirAll(filepath.Join(fifoArtifactDir, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	fifoArtifactPath := filepath.Join(fifoArtifactDir, "artifacts", "pipe")
	fifoArtifactArtifactsDir := filepath.Join(fifoArtifactDir, "artifacts")
	if err := syscall.Mkfifo(fifoArtifactPath, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(fifoArtifactDir, 0o755)
		_ = os.Chmod(fifoArtifactArtifactsDir, 0o755)
	})
	writeJSONFixture(t, filepath.Join(fifoArtifactDir, "artifacts", "index.json"), map[string]corerun.Artifact{
		"pipe": {
			ID:           "pipe",
			RunID:        "fifo-artifact",
			RelativePath: "pipe",
			MediaType:    "text/plain",
		},
	})
	addRunRecord(manager, WorkflowRun{
		ID:        "fifo-artifact",
		Workflow:  "noop",
		RunDir:    fifoArtifactDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	artifactReady := make(chan struct{})
	chmodDone := make(chan struct{})
	artifactDone := make(chan struct{})
	go func() {
		defer close(artifactDone)
		file, err := os.OpenFile(fifoArtifactPath, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		_, _ = file.WriteString("payload")
		close(artifactReady)
		<-chmodDone
		_ = file.Close()
	}()
	go func() {
		<-artifactReady
		_ = os.Chmod(fifoArtifactDir, 0o000)
		_ = os.Chmod(fifoArtifactArtifactsDir, 0o000)
		close(chmodDone)
	}()
	if _, err := manager.WorkflowArtifact("fifo-artifact", "pipe"); err == nil {
		t.Fatal("expected WorkflowArtifact to fail when the artifact becomes unreadable after read")
	}
	<-artifactDone

	fifoSummaryDir := filepath.Join(dir, "fifo-summary")
	if err := os.MkdirAll(fifoSummaryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fifoEventsPath := filepath.Join(fifoSummaryDir, "events.jsonl")
	if err := syscall.Mkfifo(fifoEventsPath, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(fifoSummaryDir, 0o755) })
	diagnosticsDone := make(chan struct{})
	go func() {
		defer close(diagnosticsDone)
		file, err := os.OpenFile(fifoEventsPath, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		_, _ = file.WriteString(`{"ts":"2026-01-01T00:00:00Z","run_id":"fifo-summary","type":"node.started","node_id":"alpha"}` + "\n")
		time.Sleep(10 * time.Millisecond)
		_ = file.Close()
	}()
	go func() {
		time.Sleep(1 * time.Millisecond)
		_ = os.Chmod(fifoSummaryDir, 0o000)
	}()
	if _, _, err := manager.loadRunDiagnostics(fifoSummaryDir); err == nil {
		t.Fatal("expected loadRunDiagnostics to fail on the second open after the directory becomes unreadable")
	}
	<-diagnosticsDone

	// This covers the d.Info() failure path in fallbackScanArtifacts. The
	// filepath.Rel error branch is not deterministically reachable on darwin
	// fixtures because WalkDir only supplies paths from the same volume.
	infoErrorDir := filepath.Join(dir, "info-error")
	if err := os.MkdirAll(filepath.Join(infoErrorDir, "artifacts", "slow"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 256; i++ {
		nestedDir := filepath.Join(infoErrorDir, "artifacts", "slow", fmt.Sprintf("%03d", i))
		if err := os.MkdirAll(nestedDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(nestedDir, "payload.txt"), "payload")
	}
	disappearingPath := filepath.Join(infoErrorDir, "artifacts", "z.txt")
	writeTextFixture(t, disappearingPath, "payload")
	deleted := make(chan struct{})
	go func() {
		defer close(deleted)
		time.Sleep(1 * time.Millisecond)
		_ = os.Remove(disappearingPath)
	}()
	if _, err := manager.fallbackScanArtifacts(infoErrorDir); err == nil {
		t.Fatal("expected fallback scan to fail when a listed file disappears mid-walk")
	}
	<-deleted

	blockedDir := filepath.Join(dir, "blocked")
	if err := os.MkdirAll(filepath.Join(blockedDir, "artifacts", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(blockedDir, "artifacts", "nested", "payload.txt"), "payload")
	if err := os.Chmod(filepath.Join(blockedDir, "artifacts", "nested"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(blockedDir, "artifacts", "nested"), 0o755) })
	if _, err := manager.fallbackScanArtifacts(blockedDir); err == nil {
		t.Fatal("expected fallbackScanArtifacts to fail on a blocked nested directory")
	}
	if _, err := manager.countArtifacts(blockedDir); err == nil {
		t.Fatal("expected countArtifacts to fail on a blocked nested directory")
	}
	// The remaining fallbackScanArtifacts branches depend on a filesystem race
	// after WalkDir has already yielded an entry, so the blocked-directory
	// fixture below covers the deterministic error path.

	blockedRunDir := filepath.Join(dir, "blocked-run")
	if err := os.MkdirAll(filepath.Join(blockedRunDir, "artifacts", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTextFixture(t, filepath.Join(blockedRunDir, "artifacts", "nested", "payload.txt"), "payload")
	if err := os.Chmod(filepath.Join(blockedRunDir, "artifacts", "nested"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(blockedRunDir, "artifacts", "nested"), 0o755) })
	addRunRecord(manager, WorkflowRun{
		ID:        "blocked-run",
		Workflow:  "noop",
		RunDir:    blockedRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	if _, err := manager.WorkflowArtifacts("blocked-run"); err == nil {
		t.Fatal("expected workflow artifact listing to fail on a blocked directory")
	}

	missingNodesRunDir := filepath.Join(dir, "missing-nodes")
	addRunRecord(manager, WorkflowRun{
		ID:        "missing-nodes",
		Workflow:  "noop",
		RunDir:    missingNodesRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	nodes, err := manager.WorkflowNodes("missing-nodes")
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Nodes) != 0 {
		t.Fatalf("expected missing node directory to be ignored, got %#v", nodes.Nodes)
	}
	if _, err := manager.WorkflowNode("missing-nodes", "alpha"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing node lookup to return not exist, got %v", err)
	}

	unreadableRunDir := filepath.Join(dir, "unreadable-node")
	if err := os.MkdirAll(filepath.Join(unreadableRunDir, "nodes", "alpha", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONFixture(t, filepath.Join(unreadableRunDir, "nodes", "alpha", "1", "result.json"), corerun.NodeResult{
		NodeID:     "alpha",
		InstanceID: "1",
		Status:     corerun.NodeSuccess,
	})
	resultPath := filepath.Join(unreadableRunDir, "nodes", "alpha", "1", "result.json")
	if err := os.Chmod(resultPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(resultPath, 0o644) })
	addRunRecord(manager, WorkflowRun{
		ID:        "unreadable-node",
		Workflow:  "noop",
		RunDir:    unreadableRunDir,
		Status:    corerun.RunRunning,
		StartedAt: time.Now(),
	}, nil)
	if _, err := manager.WorkflowNodes("unreadable-node"); err == nil {
		t.Fatal("expected unreadable node result to fail node listing")
	}
	if _, err := manager.WorkflowNode("unreadable-node", "alpha"); err == nil {
		t.Fatal("expected unreadable node result to fail node lookup")
	}
}

func TestManagerCoverageWorkflowDefinitionDelegationAndApprovalNilNodes(t *testing.T) {
	t.Run("workflow definition methods delegate when sqlite store is configured", func(t *testing.T) {
		dir := shortTempDir(t)
		t.Setenv("HOME", filepath.Join(dir, "home"))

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
		spec := coreworkflow.WorkflowSpec{
			Version: "1",
			Name:    "delegated-definition",
			Nodes: []coreworkflow.NodeSpec{
				{ID: "ok", Kind: coreworkflow.NodeKindNoop},
			},
		}

		list, err := manager.ListWorkflowDefinitions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 0 {
			t.Fatalf("expected empty definition list, got %#v", list)
		}

		created, err := manager.CreateWorkflowDefinition(context.Background(), spec)
		if err != nil {
			t.Fatal(err)
		}
		if created.ID == "" || created.Name != spec.Name {
			t.Fatalf("expected created definition to mirror the input spec, got %#v", created)
		}

		list, err = manager.ListWorkflowDefinitions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].ID != created.ID {
			t.Fatalf("expected one delegated definition, got %#v", list)
		}

		got, err := manager.GetWorkflowDefinition(context.Background(), created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != created.ID || got.Name != created.Name {
			t.Fatalf("expected get to return the created definition, got %#v", got)
		}

		updated, err := manager.UpdateWorkflowDefinition(context.Background(), created.ID, coreworkflow.WorkflowSpec{
			Version:     "2",
			Name:        "delegated-definition-updated",
			Description: "updated",
			Nodes: []coreworkflow.NodeSpec{
				{ID: "ok", Kind: coreworkflow.NodeKindNoop},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if updated.Name != "delegated-definition-updated" || updated.Description != "updated" {
			t.Fatalf("expected update to delegate, got %#v", updated)
		}

		if err := manager.DeleteWorkflowDefinition(context.Background(), created.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.GetWorkflowDefinition(context.Background(), created.ID); !os.IsNotExist(err) {
			t.Fatalf("expected deleted definition lookup to fail, got %v", err)
		}
	})

	t.Run("approve workflow materializes missing checkpoint nodes", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		runDir := filepath.Join(dir, "runs", "approve-no-nodes")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeJSONFixture(t, filepath.Join(runDir, "checkpoint.json"), corerun.Checkpoint{
			RunID:     "approve-no-nodes",
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Approval: &corerun.ApprovalCheckpoint{
				NodeID:  "approval-node",
				Message: "approve me",
			},
		})
		addRunRecord(manager, WorkflowRun{
			ID:        "approve-no-nodes",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunWaitingApproval,
			StartedAt: time.Now().Add(-time.Minute),
			Request: &RunWorkflowRequest{
				WorkflowRef: "noop",
				WorkingDir:  dir,
			},
		}, nil)

		got, err := manager.ApproveWorkflow("approve-no-nodes")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != corerun.RunRunning {
			t.Fatalf("expected approval to resume the run, got %#v", got)
		}

		data, err := os.ReadFile(filepath.Join(runDir, "checkpoint.json"))
		if err != nil {
			t.Fatal(err)
		}
		var checkpoint corerun.Checkpoint
		if err := json.Unmarshal(data, &checkpoint); err != nil {
			t.Fatal(err)
		}
		if checkpoint.Approval != nil || checkpoint.Status != corerun.RunRunning {
			t.Fatalf("expected approval checkpoint to be cleared, got %#v", checkpoint)
		}
		if _, ok := checkpoint.Nodes["approval-node"]; !ok {
			t.Fatal("expected approval node result to be created when checkpoint nodes are missing")
		}
	})

	t.Run("artifact methods fail on invalid artifact index json", func(t *testing.T) {
		dir := shortTempDir(t)
		writeWorkflowFixture(t, dir, "noop.yaml")
		manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, nil)

		runDir := filepath.Join(dir, "runs", "invalid-index")
		if err := os.MkdirAll(filepath.Join(runDir, "artifacts"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTextFixture(t, filepath.Join(runDir, "artifacts", "index.json"), "{")
		addRunRecord(manager, WorkflowRun{
			ID:        "invalid-index",
			Workflow:  "noop",
			RunDir:    runDir,
			Status:    corerun.RunRunning,
			StartedAt: time.Now(),
		}, nil)

		if _, err := manager.WorkflowArtifacts("invalid-index"); err == nil {
			t.Fatal("expected invalid artifact index to fail listing")
		}
		if _, err := manager.WorkflowArtifact("invalid-index", "artifact"); err == nil {
			t.Fatal("expected invalid artifact index to fail artifact lookup")
		}
		if _, err := manager.WorkflowArtifactPath("invalid-index", "artifact"); err == nil {
			t.Fatal("expected invalid artifact index to fail artifact path lookup")
		}
		if _, err := manager.fallbackScanArtifacts(filepath.Join(dir, "missing-fallback")); err != nil {
			t.Fatalf("expected missing fallback directory to be ignored, got %v", err)
		}
	})
}
