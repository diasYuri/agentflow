package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

type upsertFailRunStore struct{}

func (s *upsertFailRunStore) LoadRuns(context.Context) ([]WorkflowRun, error) {
	return nil, nil
}

func (s *upsertFailRunStore) UpsertRun(context.Context, WorkflowRun) error {
	return errors.New("persist failed")
}

func (s *upsertFailRunStore) Close() error {
	return nil
}

func TestManagerShouldCancelQueuedWorkflowEvenWhenPersistenceFails(t *testing.T) {
	dir := shortTempDir(t)
	manager := newCoverageManager(t, dir, defaultMaxConcurrentRuns, nil, &upsertFailRunStore{})

	run := WorkflowRun{
		ID:        "queued",
		Workflow:  "noop",
		RunDir:    filepath.Join(dir, "runs", "queued"),
		Status:    corerun.RunQueued,
		StartedAt: time.Now().Add(-time.Minute),
		QueuedAt:  time.Now().Add(-time.Minute),
	}
	addRunRecord(manager, run, nil)

	got, err := manager.CancelWorkflow("queued")
	if err != nil {
		t.Fatalf("expected queued workflow cancellation to ignore persistence errors, got %v", err)
	}
	if got.Status != corerun.RunCancelled {
		t.Fatalf("expected queued workflow to be cancelled, got %#v", got)
	}
	if got.FinishedAt.IsZero() {
		t.Fatal("expected cancelled workflow to record a finished_at timestamp")
	}
}
