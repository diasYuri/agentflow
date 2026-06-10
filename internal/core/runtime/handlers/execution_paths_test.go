package handlers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

type testRunRepository struct {
	mu sync.Mutex

	baseDir string

	createRunFn       func(context.Context, corerun.RunMetadata) (corerun.RunHandle, error)
	saveWorkflowFn    func(context.Context, string, string, any, any) error
	saveNodeResultFn  func(context.Context, string, corerun.NodeResult) error
	saveCheckpointFn  func(context.Context, corerun.Checkpoint) error
	loadCheckpointFn  func(context.Context, string) (corerun.Checkpoint, error)
	clearCheckpointFn func(context.Context, string) error
	saveArtifactFn    func(context.Context, string, corerun.Artifact, []byte) error
	finalizeRunFn     func(context.Context, string, corerun.Summary) error

	createdRuns      []corerun.RunMetadata
	savedWorkflows   []struct{ runID, sourcePath string }
	savedNodeResults []corerun.NodeResult
	savedCheckpoints []corerun.Checkpoint
	savedArtifacts   []struct {
		runID string
		art   corerun.Artifact
		data  []byte
	}
	finalizedSummaries []corerun.Summary
	clearedCheckpoints []string
	checkpoints        map[string]corerun.Checkpoint
	artifactData       map[string]map[string][]byte
}

func newTestRunRepository(baseDir string) *testRunRepository {
	return &testRunRepository{
		baseDir:      baseDir,
		checkpoints:  map[string]corerun.Checkpoint{},
		artifactData: map[string]map[string][]byte{},
	}
}

func (r *testRunRepository) CreateRun(ctx context.Context, meta corerun.RunMetadata) (corerun.RunHandle, error) {
	if r.createRunFn != nil {
		return r.createRunFn(ctx, meta)
	}
	handle := corerun.RunHandle{RunID: meta.RunID, Dir: filepath.Join(r.baseDir, meta.RunID)}
	if err := os.MkdirAll(handle.Dir, 0o755); err != nil {
		return corerun.RunHandle{}, err
	}
	r.mu.Lock()
	r.createdRuns = append(r.createdRuns, meta)
	r.mu.Unlock()
	return handle, nil
}

func (r *testRunRepository) SaveWorkflow(ctx context.Context, runID string, sourcePath string, normalized any, plan any) error {
	if r.saveWorkflowFn != nil {
		return r.saveWorkflowFn(ctx, runID, sourcePath, normalized, plan)
	}
	r.mu.Lock()
	r.savedWorkflows = append(r.savedWorkflows, struct{ runID, sourcePath string }{runID: runID, sourcePath: sourcePath})
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) SaveNodeResult(ctx context.Context, runID string, result corerun.NodeResult) error {
	if r.saveNodeResultFn != nil {
		return r.saveNodeResultFn(ctx, runID, result)
	}
	r.mu.Lock()
	r.savedNodeResults = append(r.savedNodeResults, result)
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) SaveCheckpoint(ctx context.Context, checkpoint corerun.Checkpoint) error {
	if r.saveCheckpointFn != nil {
		if err := r.saveCheckpointFn(ctx, checkpoint); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.savedCheckpoints = append(r.savedCheckpoints, checkpoint)
	r.checkpoints[checkpoint.RunID] = checkpoint
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) LoadCheckpoint(ctx context.Context, runID string) (corerun.Checkpoint, error) {
	if r.loadCheckpointFn != nil {
		return r.loadCheckpointFn(ctx, runID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	checkpoint, ok := r.checkpoints[runID]
	if !ok {
		return corerun.Checkpoint{}, fmt.Errorf("checkpoint %q not found", runID)
	}
	return checkpoint, nil
}

func (r *testRunRepository) ClearCheckpoint(ctx context.Context, runID string) error {
	if r.clearCheckpointFn != nil {
		return r.clearCheckpointFn(ctx, runID)
	}
	r.mu.Lock()
	r.clearedCheckpoints = append(r.clearedCheckpoints, runID)
	delete(r.checkpoints, runID)
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) SaveArtifact(ctx context.Context, runID string, artifact corerun.Artifact, data []byte) error {
	if r.saveArtifactFn != nil {
		if err := r.saveArtifactFn(ctx, runID, artifact, data); err != nil {
			return err
		}
	}
	artifact.RunID = runID
	artifact.SizeBytes = int64(len(data))
	r.mu.Lock()
	r.savedArtifacts = append(r.savedArtifacts, struct {
		runID string
		art   corerun.Artifact
		data  []byte
	}{runID: runID, art: artifact, data: append([]byte(nil), data...)})
	if r.artifactData[runID] == nil {
		r.artifactData[runID] = map[string][]byte{}
	}
	r.artifactData[runID][artifact.ID] = append([]byte(nil), data...)
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) ListArtifacts(ctx context.Context, runID string) ([]corerun.Artifact, error) {
	return nil, nil
}

func (r *testRunRepository) ReadArtifact(ctx context.Context, runID, artifactID string) ([]byte, corerun.Artifact, error) {
	return nil, corerun.Artifact{}, nil
}

func (r *testRunRepository) FinalizeRun(ctx context.Context, runID string, summary corerun.Summary) error {
	if r.finalizeRunFn != nil {
		return r.finalizeRunFn(ctx, runID, summary)
	}
	r.mu.Lock()
	r.finalizedSummaries = append(r.finalizedSummaries, summary)
	r.mu.Unlock()
	return nil
}

func (r *testRunRepository) RunDir(runID string) (string, bool) {
	return filepath.Join(r.baseDir, runID), true
}

type testEventSink struct {
	mu sync.Mutex

	openFn  func(string) error
	emitFn  func(context.Context, corerun.Event) error
	closeFn func(context.Context) error

	openPaths []string
	events    []corerun.Event
	closed    bool
}

func (s *testEventSink) Open(path string) error {
	if s.openFn != nil {
		if err := s.openFn(path); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.openPaths = append(s.openPaths, path)
	s.mu.Unlock()
	return nil
}

func (s *testEventSink) Emit(ctx context.Context, event corerun.Event) error {
	if s.emitFn != nil {
		if err := s.emitFn(ctx, event); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
	return nil
}

func (s *testEventSink) Close(ctx context.Context) error {
	if s.closeFn != nil {
		if err := s.closeFn(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

type scriptedShellRunner struct {
	mu sync.Mutex

	runFn func(context.Context, coreports.ShellRequest) (coreports.ShellResult, error)
	calls []coreports.ShellRequest
}

func (r *scriptedShellRunner) Run(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req)
	r.mu.Unlock()
	if r.runFn != nil {
		return r.runFn(ctx, req)
	}
	return coreports.ShellResult{ExitCode: 0}, nil
}

type scriptedWorktreeProvider struct {
	mu sync.Mutex

	createFn  func(context.Context, coreports.CreateWorktreeRequest) (coreports.Worktree, error)
	statusFn  func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error)
	diffFn    func(context.Context, coreports.Worktree) (coreports.ChangeSet, error)
	applyFn   func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error)
	cleanupFn func(context.Context, coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error)

	createReqs  []coreports.CreateWorktreeRequest
	statusReqs  []coreports.Worktree
	diffReqs    []coreports.Worktree
	applyReqs   []coreports.ApplyWorktreeRequest
	cleanupReqs []coreports.CleanupWorktreeRequest
}

func (p *scriptedWorktreeProvider) Create(ctx context.Context, req coreports.CreateWorktreeRequest) (coreports.Worktree, error) {
	p.mu.Lock()
	p.createReqs = append(p.createReqs, req)
	p.mu.Unlock()
	if p.createFn != nil {
		return p.createFn(ctx, req)
	}
	path := filepath.Join(os.TempDir(), "worktree-"+req.WorkflowName)
	_ = os.MkdirAll(path, 0o755)
	return coreports.Worktree{ID: "wt-1", Name: req.WorkflowName, Path: path, Branch: "feature", BaseCommit: req.BaseCommit, WorkflowName: req.WorkflowName}, nil
}

func (p *scriptedWorktreeProvider) Status(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
	p.mu.Lock()
	p.statusReqs = append(p.statusReqs, wt)
	p.mu.Unlock()
	if p.statusFn != nil {
		return p.statusFn(ctx, wt)
	}
	return coreports.WorktreeStatus{Clean: true}, nil
}

func (p *scriptedWorktreeProvider) Diff(ctx context.Context, wt coreports.Worktree) (coreports.ChangeSet, error) {
	p.mu.Lock()
	p.diffReqs = append(p.diffReqs, wt)
	p.mu.Unlock()
	if p.diffFn != nil {
		return p.diffFn(ctx, wt)
	}
	return coreports.ChangeSet{Empty: true}, nil
}

func (p *scriptedWorktreeProvider) Apply(ctx context.Context, req coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
	p.mu.Lock()
	p.applyReqs = append(p.applyReqs, req)
	p.mu.Unlock()
	if p.applyFn != nil {
		return p.applyFn(ctx, req)
	}
	return coreports.MergeResult{Success: true}, nil
}

func (p *scriptedWorktreeProvider) Cleanup(ctx context.Context, req coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error) {
	p.mu.Lock()
	p.cleanupReqs = append(p.cleanupReqs, req)
	p.mu.Unlock()
	if p.cleanupFn != nil {
		return p.cleanupFn(ctx, req)
	}
	return coreports.CleanupResult{Removed: true}, nil
}

type testPause struct{ requested bool }

func (p *testPause) Requested() bool { return p.requested }

func mustPlan(t *testing.T, spec coreworkflow.WorkflowSpec) coreworkflow.ExecutionPlan {
	t.Helper()
	plan, err := coreworkflow.BuildPlan(spec)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func newTestExecutor(repo *testRunRepository, events *testEventSink, shell coreports.ShellRunner, agents map[string]coreports.AgentProvider, worktrees map[string]coreports.WorktreeProvider) *Executor {
	if repo == nil {
		repo = newTestRunRepository(os.TempDir())
	}
	if events == nil {
		events = &testEventSink{}
	}
	return &Executor{svc: Services{
		Runs:      repo,
		Events:    events,
		Agents:    coreports.NewStaticAgentProviderRegistry(agents),
		Shell:     shell,
		Worktrees: coreports.NewStaticWorktreeProviderRegistry(worktrees),
		Now: func() time.Time {
			return time.Date(2026, time.June, 1, 12, 0, 0, 0, time.UTC)
		},
	}}
}

func findArtifact(t *testing.T, repo *testRunRepository, runID, artifactID string) []byte {
	t.Helper()
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if repo.artifactData[runID] == nil {
		t.Fatalf("run %s has no artifacts", runID)
	}
	data, ok := repo.artifactData[runID][artifactID]
	if !ok {
		t.Fatalf("artifact %s not found for run %s", artifactID, runID)
	}
	return append([]byte(nil), data...)
}

func TestShouldExecuteWorkflowSuccessfullyWhenBashNodeWritesArtifactAndWorkflowOutputs(t *testing.T) {
	t.Setenv("TEST_SECRET", "token-123")
	workingDir := t.TempDir()
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		if strings.Contains(req.Command, "write-report") {
			if err := os.MkdirAll(req.WorkingDir, 0o755); err != nil {
				return coreports.ShellResult{}, err
			}
			if err := os.WriteFile(filepath.Join(req.WorkingDir, "report.md"), []byte("secret token-123"), 0o644); err != nil {
				return coreports.ShellResult{}, err
			}
			return coreports.ShellResult{Stdout: "done token-123\n", Stderr: "warn token-123\n", ExitCode: 0}, nil
		}
		return coreports.ShellResult{ExitCode: 0}, nil
	}}
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "success-flow",
		Secrets: map[string]coreworkflow.SecretSpec{"token": {Env: "TEST_SECRET", Required: true}},
		Outputs: map[string]coreworkflow.OutputSpec{
			"summary": {Value: "${nodes.write.stdout}", Type: "string"},
		},
		Nodes: []coreworkflow.NodeSpec{{
			ID:      "write",
			Kind:    coreworkflow.NodeKindBash,
			Command: "write-report",
			Outputs: map[string]coreworkflow.NodeOutputSpec{"stdout": {Type: "string"}},
			Artifacts: []coreworkflow.ArtifactSpec{{
				Name: "report",
				Path: "report.md",
			}},
		}},
	})
	result, err := Execute(context.Background(), newTestExecutor(repo, events, shell, nil, nil).svc, ExecutionRequest{
		RunID:              "run-success",
		WorkflowSourcePath: filepath.Join(workingDir, "workflow.yaml"),
		Plan:               plan,
		Inputs:             map[string]any{},
		WorkingDir:         workingDir,
		Tag:                "smoke",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if result.Summary.Tag != "smoke" {
		t.Fatalf("expected summary tag smoke, got %q", result.Summary.Tag)
	}
	if result.FailureReason != "" {
		t.Fatalf("expected empty failure reason, got %q", result.FailureReason)
	}
	if len(repo.clearedCheckpoints) != 1 || repo.clearedCheckpoints[0] != "run-success" {
		t.Fatalf("expected checkpoint cleanup, got %#v", repo.clearedCheckpoints)
	}
	if len(repo.finalizedSummaries) != 1 || repo.finalizedSummaries[0].Status != corerun.RunSuccess {
		t.Fatalf("expected finalized success summary, got %#v", repo.finalizedSummaries)
	}
	if len(events.events) == 0 {
		t.Fatal("expected events to be emitted")
	}
	if got := findArtifact(t, repo, "run-success", "workflow/outputs.json"); !strings.Contains(string(got), "[REDACTED]") {
		t.Fatalf("expected masked workflow outputs artifact, got %s", string(got))
	}
	if got := findArtifact(t, repo, "run-success", "nodes/write/artifacts/report"); !strings.Contains(string(got), "[REDACTED]") {
		t.Fatalf("expected masked declared artifact, got %s", string(got))
	}
	if len(repo.savedNodeResults) == 0 || !strings.Contains(repo.savedNodeResults[0].Stdout, corerun.MaskReplacement) {
		t.Fatalf("expected masked node stdout, got %#v", repo.savedNodeResults)
	}
}

func TestShouldResumeRunWhenResumeRunIDProvided(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	restartPlan := coreworkflow.WorkflowSpec{Version: "1", Name: "resume-flow", Nodes: []coreworkflow.NodeSpec{{ID: "first", Kind: coreworkflow.NodeKindNoop}, {ID: "retry", Kind: coreworkflow.NodeKindNoop}}}
	checkpointPlan := restartPlan
	checkpoint := corerun.Checkpoint{
		RunID:        "resume-1",
		Workflow:     checkpointPlan,
		WorkflowPath: "workflow.yaml",
		Status:       corerun.RunRunning,
		Cursor:       0,
		RetryNodeID:  "retry",
		Inputs:       map[string]any{"name": "value"},
		StartedAt:    time.Date(2026, time.June, 1, 10, 0, 0, 0, time.UTC),
		Tag:          "from-checkpoint",
		Nodes: map[string]corerun.NodeResult{
			"first": {RunID: "resume-1", NodeID: "first", Status: corerun.NodeSuccess, Output: "done"},
			"retry": {RunID: "resume-1", NodeID: "retry", Status: corerun.NodeFailed, Error: "previous failure"},
		},
	}
	repo.checkpoints[checkpoint.RunID] = checkpoint
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if result.RunID != "resume-1" {
		t.Fatalf("expected resumed run id, got %q", result.RunID)
	}
	if len(repo.createdRuns) != 1 || repo.createdRuns[0].Tag != "from-checkpoint" {
		t.Fatalf("expected checkpoint tag to be reused, got %#v", repo.createdRuns)
	}
	if len(repo.savedCheckpoints) == 0 || repo.savedCheckpoints[0].Cursor != 1 {
		t.Fatalf("expected resume checkpoint cursor 1, got %#v", repo.savedCheckpoints)
	}
	if _, ok := result.Summary.Nodes["first"]; !ok {
		t.Fatal("expected preserved checkpoint node in summary")
	}
}

func TestShouldWaitForApprovalWhenApprovalNodeRequestsApproval(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "approval-flow",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "start", Kind: coreworkflow.NodeKindNoop},
			{ID: "gate", Kind: coreworkflow.NodeKindApproval, DependsOn: []string{"start"}, Message: "Approve ${run.workflow}?"},
		},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "approval-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunWaitingApproval {
		t.Fatalf("expected wait approval, got %s", result.Status)
	}
	if result.ApprovalNodeID != "gate" {
		t.Fatalf("expected approval node gate, got %q", result.ApprovalNodeID)
	}
	if result.ApprovalMessage != "Approve approval-flow?" {
		t.Fatalf("unexpected approval message: %q", result.ApprovalMessage)
	}
	if result.FailureReason != "" {
		t.Fatalf("expected empty failure reason, got %q", result.FailureReason)
	}
	if len(repo.savedCheckpoints) == 0 || repo.savedCheckpoints[len(repo.savedCheckpoints)-1].Approval == nil {
		t.Fatalf("expected approval checkpoint, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldPauseManuallyWhenPauseRequestedBeforeNodeExecution(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	pause := &testPause{requested: true}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{Version: "1", Name: "pause-flow", Nodes: []coreworkflow.NodeSpec{{ID: "start", Kind: coreworkflow.NodeKindNoop}}})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "pause-run", Plan: plan, WorkingDir: t.TempDir(), Pause: pause})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunPaused {
		t.Fatalf("expected paused, got %s", result.Status)
	}
	if len(repo.savedCheckpoints) == 0 || repo.savedCheckpoints[len(repo.savedCheckpoints)-1].Reason != corerun.PauseReasonManual {
		t.Fatalf("expected manual pause checkpoint, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldPauseWhenNodeFailsAndPauseWhenFailEnabled(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		return coreports.ShellResult{Stdout: "", Stderr: "boom", ExitCode: 2}, nil
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version:   "1",
		Name:      "fail-pause",
		Execution: coreworkflow.ExecutionSpec{PauseWhenFail: true},
		Nodes:     []coreworkflow.NodeSpec{{ID: "broken", Kind: coreworkflow.NodeKindBash, Command: "fail"}},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "fail-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunPaused {
		t.Fatalf("expected paused, got %s", result.Status)
	}
	if len(repo.savedCheckpoints) == 0 || repo.savedCheckpoints[len(repo.savedCheckpoints)-1].Reason != corerun.PauseReasonPauseWhenFail {
		t.Fatalf("expected pause_when_fail checkpoint, got %#v", repo.savedCheckpoints)
	}
}

func TestShouldSkipNodeWhenDependencyOrWhenConditionPreventsExecution(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "skip-flow"},
		Order:    []string{"producer", "missing-dep", "conditional"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"producer":    {Spec: coreworkflow.NodeSpec{ID: "producer", Kind: coreworkflow.NodeKindNoop}},
			"missing-dep": {Spec: coreworkflow.NodeSpec{ID: "missing-dep", Kind: coreworkflow.NodeKindNoop, DependsOn: []string{"unknown"}}},
			"conditional": {Spec: coreworkflow.NodeSpec{ID: "conditional", Kind: coreworkflow.NodeKindNoop, When: "false"}},
		},
	}
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "skip-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if got := result.Summary.Nodes["missing-dep"]; got.Status != corerun.NodeSkipped {
		t.Fatalf("expected dependency skip, got %#v", got.Status)
	}
	if got := result.Summary.Nodes["conditional"]; got.Status != corerun.NodeSkipped {
		t.Fatalf("expected when skip, got %#v", got.Status)
	}
}

func TestShouldRetryFailedNodeBeforeSucceeding(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	var calls int
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		calls++
		if calls == 1 {
			return coreports.ShellResult{Stderr: "first attempt failed", ExitCode: 1}, nil
		}
		return coreports.ShellResult{Stdout: "ok", ExitCode: 0}, nil
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "retry-flow",
		Nodes:   []coreworkflow.NodeSpec{{ID: "retry", Kind: coreworkflow.NodeKindBash, Command: "run", Retries: 1}},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "retry-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if calls != 2 {
		t.Fatalf("expected 2 shell calls, got %d", calls)
	}
	if result.Summary.Retries != 1 {
		t.Fatalf("expected 1 retry, got %d", result.Summary.Retries)
	}
	if len(events.events) == 0 {
		t.Fatal("expected retry events to be emitted")
	}
}

func TestShouldJumpToEarlierNodeWhenGoToIfMatches(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	cancelCtx, cancel := context.WithCancel(context.Background())
	events := &testEventSink{emitFn: func(ctx context.Context, event corerun.Event) error {
		if event.Type == "node.completed" && event.NodeID == "jump" {
			cancel()
		}
		return nil
	}}
	executor := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("run-1", mustPlan(t, coreworkflow.WorkflowSpec{Version: "1", Name: "jump-flow", Nodes: []coreworkflow.NodeSpec{{ID: "start", Kind: coreworkflow.NodeKindNoop}, {ID: "jump", Kind: coreworkflow.NodeKindNoop, GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "start"}}}}), map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)
	if err := executor.executeNodes(cancelCtx, state, state.plan, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation after jump, got %v", err)
	}
}

func TestShouldReturnErrorWhenGoToIfTargetIsUnknown(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("run-1", coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "1", Name: "jump-error"},
		Order:    []string{"start", "jump"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"start": {Spec: coreworkflow.NodeSpec{ID: "start", Kind: coreworkflow.NodeKindNoop}},
			"jump":  {Spec: coreworkflow.NodeSpec{ID: "jump", Kind: coreworkflow.NodeKindNoop, GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "missing"}}},
		},
	}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)
	if err := executor.executeNodes(context.Background(), state, state.plan, 0); err == nil || !strings.Contains(err.Error(), "unknown go_to_if target") {
		t.Fatalf("expected unknown target error, got %v", err)
	}
}

func TestShouldSetUpAndFinalizeWorktreeWhenNoChanges(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &scriptedWorktreeProvider{
		createFn: func(ctx context.Context, req coreports.CreateWorktreeRequest) (coreports.Worktree, error) {
			path := filepath.Join(t.TempDir(), "wt")
			if err := os.MkdirAll(path, 0o755); err != nil {
				return coreports.Worktree{}, err
			}
			return coreports.Worktree{ID: "wt-1", Name: "wt-flow", Path: path, Branch: "feature", BaseCommit: req.BaseCommit, WorkflowName: req.WorkflowName}, nil
		},
		statusFn: func(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: true, Commands: []coreports.GitCommand{{Command: "git status --porcelain=v1", ExitCode: 0}}}, nil
		},
	}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		if req.Command == "git rev-parse HEAD" {
			return coreports.ShellResult{Stdout: "abc123\n", ExitCode: 0}, nil
		}
		return coreports.ShellResult{ExitCode: 0}, nil
	}}
	executor := newTestExecutor(repo, events, shell, nil, map[string]coreports.WorktreeProvider{"git": provider})
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version:  "1",
		Name:     "wt-flow",
		Worktree: coreworkflow.WorktreeSpec{Enabled: true, Base: "current", Cleanup: coreworkflow.WorktreeCleanupSpec{OnSuccess: ptrBool(true)}},
		Nodes:    []coreworkflow.NodeSpec{{ID: "ok", Kind: coreworkflow.NodeKindNoop}},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "wt-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if len(provider.createReqs) != 1 || provider.createReqs[0].CleanPolicy != coreports.WorktreeCleanRequire {
		t.Fatalf("unexpected create requests: %#v", provider.createReqs)
	}
	if len(provider.statusReqs) == 0 {
		t.Fatal("expected final worktree status check")
	}
	if len(repo.savedArtifacts) == 0 {
		t.Fatal("expected worktree artifacts to be saved")
	}
	foundStatus := false
	for _, art := range repo.savedArtifacts {
		if art.art.ID == "worktree/status.json" {
			foundStatus = true
			break
		}
	}
	if !foundStatus {
		t.Fatalf("expected worktree status artifact, got %#v", repo.savedArtifacts)
	}
}

func TestShouldRestoreWorktreeWhenCheckpointHasValidStateAndDrift(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	provider := &scriptedWorktreeProvider{
		statusFn: func(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: false}, nil
		},
	}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		if req.Command == "git rev-parse HEAD" {
			return coreports.ShellResult{Stdout: "destination-head\n", ExitCode: 0}, nil
		}
		return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
	}}
	executor := newTestExecutor(repo, &testEventSink{}, shell, nil, map[string]coreports.WorktreeProvider{"git": provider})
	worktreeDir := filepath.Join(t.TempDir(), "wt")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state := newExecutionState("resume-2", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "resume-wt"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	checkpoint := corerun.Checkpoint{
		RunID:    "resume-2",
		Workflow: coreworkflow.WorkflowSpec{Name: "resume-wt", Worktree: coreworkflow.WorktreeSpec{Enabled: true, Provider: "codex"}},
		Worktree: &corerun.WorktreeCheckpoint{Enabled: true, Provider: "", AgentProvider: "", ID: "wt-1", Name: "resume-wt", Path: worktreeDir, BaseCommit: "base-1", WorkflowName: "resume-wt", DestinationWorkingDir: t.TempDir()},
	}
	if err := executor.restoreWorktree(context.Background(), state, checkpoint); err != nil {
		t.Fatalf("restore worktree failed: %v", err)
	}
	if !state.worktreeEnabled || state.worktreePath != worktreeDir {
		t.Fatalf("expected worktree state restored, got %#v", state)
	}
	if len(provider.statusReqs) != 1 {
		t.Fatalf("expected one status request, got %#v", provider.statusReqs)
	}
	if len(executor.svc.Events.(*testEventSink).events) == 0 {
		t.Fatal("expected drift event to be emitted")
	}
}

func TestShouldExecuteFanOutWhenFailFastCancelsRemainingItems(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("fanout-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "fanout"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	result := executor.executeFanOut(context.Background(), state, coreworkflow.NodeSpec{ID: "fanout"}, []any{"good", "bad"}, 1, true, []string{"cancel"}, []string{"final"}, nil, func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
		if index == 0 {
			return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeFailed, Error: "boom"}
		}
		return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeSuccess, Output: item}
	})
	if result.Status != corerun.NodeCancelled {
		t.Fatalf("expected cancelled fan-out result, got %s", result.Status)
	}
	if len(result.Outputs) != 2 {
		t.Fatalf("expected two outputs, got %#v", result.Outputs)
	}
	if len(state.results) != 1 {
		t.Fatalf("expected aggregated fan-out result recorded, got %#v", state.results)
	}
}

func TestShouldExecuteMapAndExpandedThroughDispatchHelpers(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	mapPlan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "map-flow"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"batch": {Spec: coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${inputs.items}"}, ChildPlan: &coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "map-flow/batch"}, Order: []string{"child"}, Nodes: map[string]coreworkflow.PlannedNode{"child": {Spec: coreworkflow.NodeSpec{ID: "child", Kind: coreworkflow.NodeKindNoop}}}}},
		},
	}
	state := newExecutionState("map-1", mapPlan, map[string]any{"items": []any{}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)
	if result := executor.executeNode(context.Background(), state, mapPlan.Nodes["batch"].Spec); result.Status != corerun.NodeSuccess || len(result.Outputs) != 0 {
		t.Fatalf("expected empty map success, got %#v", result)
	}

	expandedPlan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "expanded-flow"}, Nodes: map[string]coreworkflow.PlannedNode{"each": {Spec: coreworkflow.NodeSpec{ID: "each", Kind: coreworkflow.NodeKindNoop, ForEach: "${inputs.items}"}}}}
	expandedState := newExecutionState("expanded-1", expandedPlan, map[string]any{"items": []any{}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	expandedState.global = semaphore.NewWeighted(1)
	if result := executor.executeNode(context.Background(), expandedState, expandedPlan.Nodes["each"].Spec); result.Status != corerun.NodeSuccess || len(result.Outputs) != 0 {
		t.Fatalf("expected empty expanded success, got %#v", result)
	}
}

func TestShouldReturnErrorAndTimeoutFromAttemptExecution(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("attempt-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "attempt"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)
	if result := executor.executeAttempt(context.Background(), state, coreworkflow.NodeSpec{ID: "missing", Kind: "unknown"}, "", nil, nil, nil, 1); result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "unsupported node kind") {
		t.Fatalf("expected unsupported node kind error, got %#v", result)
	}

	timeoutShell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		<-ctx.Done()
		return coreports.ShellResult{}, ctx.Err()
	}}
	timeoutExecutor := newTestExecutor(repo, &testEventSink{}, timeoutShell, nil, nil)
	timeoutState := newExecutionState("attempt-2", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "attempt", Defaults: coreworkflow.DefaultsSpec{Timeout: 1}}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), timeoutExecutor.now())
	timeoutState.global = semaphore.NewWeighted(1)
	result := timeoutExecutor.executeAttempt(context.Background(), timeoutState, coreworkflow.NodeSpec{ID: "shell", Kind: coreworkflow.NodeKindBash, Command: "sleep", Timeout: 1}, "", nil, nil, nil, 1)
	if result.Status != corerun.NodeTimeout {
		t.Fatalf("expected timeout status, got %#v", result)
	}
}

func TestShouldRunAfterSuccessHookAndPersistArtifacts(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		switch req.Command {
		case "echo node":
			return coreports.ShellResult{Stdout: "node-ok\n", ExitCode: 0}, nil
		case "echo hook":
			return coreports.ShellResult{Stdout: "hook-ok\n", Stderr: "hook-warn\n", ExitCode: 0}, nil
		default:
			return coreports.ShellResult{ExitCode: 0}, nil
		}
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "hook-flow",
		Hooks:   []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseAfterSuccess), Kind: "shell", Command: "echo hook"}},
		Nodes:   []coreworkflow.NodeSpec{{ID: "ok", Kind: coreworkflow.NodeKindBash, Command: "echo node"}},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "hook-run", Plan: plan, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result.Status != corerun.RunSuccess {
		t.Fatalf("expected success, got %s", result.Status)
	}
	if len(repo.savedArtifacts) == 0 {
		t.Fatal("expected hook artifacts to be saved")
	}
	foundHook := false
	for _, art := range repo.savedArtifacts {
		if strings.Contains(art.art.ID, "hooks/after_success") {
			foundHook = true
			break
		}
	}
	if !foundHook {
		t.Fatalf("expected after-success hook artifacts, got %#v", repo.savedArtifacts)
	}
}

func TestShouldReturnFailedAndRunFailureHooksWhenNodeFailsWithoutPause(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		switch req.Command {
		case "echo fail":
			return coreports.ShellResult{Stderr: "node failed", ExitCode: 1}, nil
		case "echo after-failure", "echo after-run":
			return coreports.ShellResult{Stdout: req.Command + "\n", ExitCode: 0}, nil
		default:
			return coreports.ShellResult{ExitCode: 0}, nil
		}
	}}
	executor := newTestExecutor(repo, events, shell, nil, nil)
	plan := mustPlan(t, coreworkflow.WorkflowSpec{
		Version: "1",
		Name:    "failure-hooks",
		Hooks: []coreworkflow.HookSpec{
			{Phase: string(coreworkflow.HookPhaseAfterFailure), Kind: "shell", Command: "echo after-failure"},
			{Phase: string(coreworkflow.HookPhaseAfterRun), Kind: "shell", Command: "echo after-run"},
		},
		Nodes: []coreworkflow.NodeSpec{{ID: "broken", Kind: coreworkflow.NodeKindBash, Command: "echo fail"}},
	})
	result, err := Execute(context.Background(), executor.svc, ExecutionRequest{RunID: "failure-run", Plan: plan, WorkingDir: t.TempDir()})
	if err == nil {
		t.Fatal("expected execute to return failure error")
	}
	if result.Status != corerun.RunFailed {
		t.Fatalf("expected failed status, got %s", result.Status)
	}
	if result.FailureReason == "" || !strings.Contains(result.FailureReason, "broken") {
		t.Fatalf("expected failure reason, got %q", result.FailureReason)
	}
	if len(repo.finalizedSummaries) == 0 || repo.finalizedSummaries[0].Status != corerun.RunFailed {
		t.Fatalf("expected failed final summary, got %#v", repo.finalizedSummaries)
	}
	if len(events.events) == 0 {
		t.Fatal("expected failure hooks events")
	}
}

func TestShouldExecuteMapAndExpandedWithItems(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	mapPlan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "map-flow"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"batch": {
				Spec:      coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${inputs.items}"},
				ChildPlan: &coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "map-flow/batch"}, Order: []string{"child"}, Nodes: map[string]coreworkflow.PlannedNode{"child": {Spec: coreworkflow.NodeSpec{ID: "child", Kind: coreworkflow.NodeKindNoop}}}},
			},
		},
	}
	mapState := newExecutionState("map-2", mapPlan, map[string]any{"items": []any{"a", "b"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	mapState.global = semaphore.NewWeighted(1)
	if result := executor.executeNode(context.Background(), mapState, mapPlan.Nodes["batch"].Spec); result.Status != corerun.NodeSuccess || len(result.Outputs) != 2 {
		t.Fatalf("expected successful map fan-out, got %#v", result)
	}

	expandedPlan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "expanded-flow"}, Nodes: map[string]coreworkflow.PlannedNode{"each": {Spec: coreworkflow.NodeSpec{ID: "each", Kind: coreworkflow.NodeKindNoop, ForEach: "${inputs.items}"}}}}
	expandedState := newExecutionState("expanded-2", expandedPlan, map[string]any{"items": []any{"x", "y"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	expandedState.global = semaphore.NewWeighted(1)
	if result := executor.executeNode(context.Background(), expandedState, expandedPlan.Nodes["each"].Spec); result.Status != corerun.NodeSuccess || len(result.Outputs) != 2 {
		t.Fatalf("expected successful expanded fan-out, got %#v", result)
	}
}

func TestShouldMaterializeDeclaredOutputsDuringAttemptExecution(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("attempt-3", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "attempt"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.global = semaphore.NewWeighted(1)
	result := executor.executeAttempt(context.Background(), state, coreworkflow.NodeSpec{ID: "ok", Kind: coreworkflow.NodeKindNoop, Outputs: map[string]coreworkflow.NodeOutputSpec{"status": {Type: "string"}}}, "", nil, nil, nil, 1)
	if result.Status != corerun.NodeSuccess || result.DeclaredOutputs["status"] != "ok" {
		t.Fatalf("expected materialized declared outputs, got %#v", result)
	}
	state.global = semaphore.NewWeighted(1)
	if result := executor.executeAttempt(context.Background(), state, coreworkflow.NodeSpec{ID: "missing", Kind: coreworkflow.NodeKindNoop, Outputs: map[string]coreworkflow.NodeOutputSpec{"missing": {Type: "string"}}}, "", nil, nil, nil, 1); result.Status != corerun.NodeFailed {
		t.Fatalf("expected declared output failure, got %#v", result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	state.global = semaphore.NewWeighted(1)
	if result := executor.executeAttempt(ctx, state, coreworkflow.NodeSpec{ID: "cancel", Kind: coreworkflow.NodeKindNoop}, "", nil, nil, nil, 1); result.Status != corerun.NodeCancelled {
		t.Fatalf("expected cancelled attempt, got %#v", result)
	}
}

func TestShouldResolveWorktreeConflictsWithAgentWhenValidationSucceeds(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	events := &testEventSink{}
	provider := &scriptedWorktreeProvider{
		statusFn: func(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: false, Commands: []coreports.GitCommand{{Command: "git status --porcelain=v1", ExitCode: 0, Stdout: " M file.txt\n"}}}, nil
		},
		diffFn: func(ctx context.Context, wt coreports.Worktree) (coreports.ChangeSet, error) {
			return coreports.ChangeSet{Empty: false, Diff: "diff --git a/file.txt b/file.txt", Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}}, Commands: []coreports.GitCommand{{Command: "git diff --name-only", ExitCode: 0}}}, nil
		},
		applyFn: func(ctx context.Context, req coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
			return coreports.MergeResult{Success: false, Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}}, Commands: []coreports.GitCommand{{Command: "apply", ExitCode: 1}}}, coreports.ErrWorktreeRecoverable
		},
	}
	headCalls := 0
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		switch req.Command {
		case "git rev-parse HEAD":
			headCalls++
			if headCalls == 1 {
				return coreports.ShellResult{Stdout: "before-head\n", ExitCode: 0}, nil
			}
			if headCalls == 2 {
				return coreports.ShellResult{Stdout: "mid-head\n", ExitCode: 0}, nil
			}
			return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
		case "git status --porcelain=v1":
			return coreports.ShellResult{Stdout: " M file.txt\n", ExitCode: 0}, nil
		case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
			return coreports.ShellResult{ExitCode: 1}, nil
		case "git diff --cached --name-only", "git diff --name-only":
			return coreports.ShellResult{ExitCode: 0}, nil
		default:
			return coreports.ShellResult{ExitCode: 0}, nil
		}
	}}
	agent := &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}
	executor := newTestExecutor(repo, events, shell, map[string]coreports.AgentProvider{"codex": agent}, map[string]coreports.WorktreeProvider{"git": provider})
	state := newExecutionState("wt-resolve", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "wt-flow", Worktree: coreworkflow.WorktreeSpec{Enabled: true, Merge: coreworkflow.WorktreeMergeSpec{OnConflict: "agent"}}}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), executor.now())
	state.worktreeEnabled = true
	state.worktreeProvider = "git"
	state.worktreeAgentProvider = "codex"
	state.worktree = coreports.Worktree{ID: "wt-1", Name: "wt-flow", Path: filepath.Join(t.TempDir(), "worktree"), Branch: "feature", BaseCommit: "base-1", WorkflowName: "wt-flow"}
	state.worktreePath = state.worktree.Path
	state.destinationWorkingDir = filepath.Join(t.TempDir(), "destination")
	if err := os.MkdirAll(state.destinationWorkingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	state.baseWorkingDir = state.destinationWorkingDir
	meta, err := executor.finalizeWorktree(context.Background(), state)
	if err != nil {
		t.Fatalf("finalize worktree failed: %v", err)
	}
	if meta.MergeStatus != corerun.WorktreeMergeMerged {
		t.Fatalf("expected merged worktree, got %#v", meta)
	}
	if meta.AgentResolutionStatus != corerun.WorktreeAgentResolutionResolved {
		t.Fatalf("expected resolved agent status, got %#v", meta)
	}
	if len(repo.savedArtifacts) == 0 {
		t.Fatal("expected worktree artifacts to be saved")
	}
	foundConflicts := false
	foundMerge := false
	for _, art := range repo.savedArtifacts {
		switch art.art.ID {
		case "worktree/conflicts.json":
			foundConflicts = true
		case "worktree/merge.log":
			foundMerge = true
		}
	}
	if !foundConflicts || !foundMerge {
		t.Fatalf("expected conflict and merge artifacts, got %#v", repo.savedArtifacts)
	}
	if len(events.events) == 0 {
		t.Fatal("expected worktree events to be emitted")
	}
}

func ptrBool(v bool) *bool { return &v }
