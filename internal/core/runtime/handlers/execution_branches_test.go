package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestShouldCoverSetupWorktreeAndResolveBaseCommitErrors(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	plan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{
		Name: "worktree-flow",
		Worktree: coreworkflow.WorktreeSpec{
			Enabled: true,
			Base:    "current",
		},
	}}
	state := newExecutionState("run-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.baseWorkingDir = tmp

	t.Run("returns_base_commit_without_shell_lookup_when_base_is_explicit", func(t *testing.T) {
		e := &Executor{}
		base, err := e.resolveBaseCommit(ctx, tmp, "abc123")
		if err != nil {
			t.Fatalf("resolveBaseCommit failed: %v", err)
		}
		if base != "abc123" {
			t.Fatalf("expected explicit base commit to pass through, got %q", base)
		}
	})

	t.Run("returns_error_when_worktree_registry_is_missing", func(t *testing.T) {
		e := &Executor{svc: Services{Runs: newTestRunRepository(t.TempDir())}}
		err := e.setupWorktree(ctx, state, plan, tmp)
		if err == nil || !strings.Contains(err.Error(), "no worktree registry") {
			t.Fatalf("expected missing registry error, got %v", err)
		}
	})

	t.Run("returns_error_when_git_provider_is_missing", func(t *testing.T) {
		e := &Executor{svc: Services{
			Runs:      newTestRunRepository(t.TempDir()),
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{}),
			Shell:     &scriptedShellRunner{},
		}}
		err := e.setupWorktree(ctx, state, plan, tmp)
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("expected missing git provider error, got %v", err)
		}
	})

	t.Run("returns_error_when_current_head_cannot_be_resolved", func(t *testing.T) {
		e := &Executor{svc: Services{
			Runs: newTestRunRepository(t.TempDir()),
			Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				if req.Command == "git rev-parse HEAD" {
					return coreports.ShellResult{ExitCode: 1, Stderr: "fatal: not a git repository"}, nil
				}
				return coreports.ShellResult{ExitCode: 0}, nil
			}},
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{
				"git": &scriptedWorktreeProvider{},
			}),
		}}
		err := e.setupWorktree(ctx, state, plan, tmp)
		if err == nil || !strings.Contains(err.Error(), "unable to resolve current HEAD") {
			t.Fatalf("expected current head resolution error, got %v", err)
		}
	})

	t.Run("returns_error_when_provider_create_fails", func(t *testing.T) {
		provider := &scriptedWorktreeProvider{createFn: func(ctx context.Context, req coreports.CreateWorktreeRequest) (coreports.Worktree, error) {
			return coreports.Worktree{}, errors.New("create failed")
		}}
		e := &Executor{svc: Services{
			Runs: newTestRunRepository(t.TempDir()),
			Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				if req.Command == "git rev-parse HEAD" {
					return coreports.ShellResult{Stdout: "base-1\n", ExitCode: 0}, nil
				}
				return coreports.ShellResult{ExitCode: 0}, nil
			}},
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider}),
		}}
		err := e.setupWorktree(ctx, state, plan, tmp)
		if err == nil || !strings.Contains(err.Error(), "create failed") {
			t.Fatalf("expected create error, got %v", err)
		}
	})

	t.Run("returns_error_when_artifact_persistence_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.saveArtifactFn = func(ctx context.Context, runID string, artifact corerun.Artifact, data []byte) error {
			return errors.New("artifact write failed")
		}
		provider := &scriptedWorktreeProvider{}
		e := &Executor{svc: Services{
			Runs: repo,
			Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				if req.Command == "git rev-parse HEAD" {
					return coreports.ShellResult{Stdout: "base-2\n", ExitCode: 0}, nil
				}
				return coreports.ShellResult{ExitCode: 0}, nil
			}},
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider}),
		}}
		err := e.setupWorktree(ctx, state, plan, tmp)
		if err == nil || !strings.Contains(err.Error(), "failed to save worktree status artifact") {
			t.Fatalf("expected artifact persistence error, got %v", err)
		}
		// The JSON marshal branch inside setupWorktree is intentionally not exercised here.
		// The artifact payload is built exclusively from strings and booleans, so the
		// marshal error path is not reachable without changing production code.
	})
}

func TestShouldRejectInvalidRestoreWorktreeState(t *testing.T) {
	ctx := context.Background()
	repo := newTestRunRepository(t.TempDir())
	state := newExecutionState("resume-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "resume-wt"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())

	makeCheckpoint := func() corerun.Checkpoint {
		return corerun.Checkpoint{
			RunID: "resume-1",
			Workflow: coreworkflow.WorkflowSpec{
				Name:     "resume-wt",
				Worktree: coreworkflow.WorktreeSpec{Enabled: true, Provider: "codex"},
			},
			Worktree: &corerun.WorktreeCheckpoint{
				Enabled:               true,
				Provider:              "",
				AgentProvider:         "",
				ID:                    "wt-1",
				Name:                  "resume-wt",
				Path:                  filepath.Join(t.TempDir(), "worktree"),
				BaseCommit:            "base-1",
				WorkflowName:          "resume-wt",
				DestinationWorkingDir: t.TempDir(),
			},
		}
	}

	t.Run("rejects_missing_worktree_state", func(t *testing.T) {
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": &scriptedWorktreeProvider{}}), Shell: &scriptedShellRunner{}}}
		checkpoint := makeCheckpoint()
		checkpoint.Worktree = nil
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "missing worktree state") {
			t.Fatalf("expected missing worktree state error, got %v", err)
		}
	})

	t.Run("rejects_missing_registry", func(t *testing.T) {
		e := &Executor{svc: Services{Runs: repo, Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, makeCheckpoint()); err == nil || !strings.Contains(err.Error(), "no worktree registry") {
			t.Fatalf("expected registry error, got %v", err)
		}
	})

	t.Run("rejects_missing_provider", func(t *testing.T) {
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{}), Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, makeCheckpoint()); err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("expected provider error, got %v", err)
		}
	})

	t.Run("rejects_empty_path", func(t *testing.T) {
		checkpoint := makeCheckpoint()
		checkpoint.Worktree.Path = ""
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": &scriptedWorktreeProvider{}}), Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "path is empty") {
			t.Fatalf("expected empty path error, got %v", err)
		}
	})

	t.Run("rejects_missing_path", func(t *testing.T) {
		checkpoint := makeCheckpoint()
		checkpoint.Worktree.Path = filepath.Join(t.TempDir(), "missing")
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": &scriptedWorktreeProvider{}}), Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "not usable") {
			t.Fatalf("expected missing path error, got %v", err)
		}
	})

	t.Run("rejects_non_directory_path", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "worktree.txt")
		if err := os.WriteFile(file, []byte("not a directory"), 0o644); err != nil {
			t.Fatal(err)
		}
		checkpoint := makeCheckpoint()
		checkpoint.Worktree.Path = file
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": &scriptedWorktreeProvider{}}), Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "is not a directory") {
			t.Fatalf("expected not-a-directory error, got %v", err)
		}
	})

	t.Run("rejects_empty_destination", func(t *testing.T) {
		checkpoint := makeCheckpoint()
		checkpoint.Worktree.DestinationWorkingDir = ""
		if err := os.MkdirAll(checkpoint.Worktree.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		e := &Executor{svc: Services{Runs: repo, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": &scriptedWorktreeProvider{}}), Shell: &scriptedShellRunner{}}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "destination is empty") {
			t.Fatalf("expected empty destination error, got %v", err)
		}
	})

	t.Run("rejects_unavailable_destination_head", func(t *testing.T) {
		checkpoint := makeCheckpoint()
		if err := os.MkdirAll(checkpoint.Worktree.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		provider := &scriptedWorktreeProvider{}
		e := &Executor{svc: Services{
			Runs: repo,
			Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				if req.Command == "git rev-parse HEAD" {
					return coreports.ShellResult{ExitCode: 1, Stderr: "missing head"}, nil
				}
				return coreports.ShellResult{ExitCode: 0}, nil
			}},
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider}),
		}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "unable to resolve destination HEAD") {
			t.Fatalf("expected head resolution error, got %v", err)
		}
	})

	t.Run("rejects_status_failure", func(t *testing.T) {
		checkpoint := makeCheckpoint()
		if err := os.MkdirAll(checkpoint.Worktree.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		provider := &scriptedWorktreeProvider{statusFn: func(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{}, errors.New("status failed")
		}}
		e := &Executor{svc: Services{
			Runs: repo,
			Shell: &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
				if req.Command == "git rev-parse HEAD" {
					return coreports.ShellResult{Stdout: "dest-head\n", ExitCode: 0}, nil
				}
				return coreports.ShellResult{ExitCode: 0}, nil
			}},
			Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider}),
		}}
		if err := e.restoreWorktree(ctx, state, checkpoint); err == nil || !strings.Contains(err.Error(), "status failed during resume") {
			t.Fatalf("expected status error, got %v", err)
		}
	})
}

func TestShouldRejectInvalidResumeStates(t *testing.T) {
	ctx := context.Background()
	baseCheckpoint := corerun.Checkpoint{
		RunID:        "resume-1",
		Workflow:     coreworkflow.WorkflowSpec{Name: "resume-flow"},
		WorkflowPath: "workflow.yaml",
		Inputs:       map[string]any{"name": "value"},
		StartedAt:    time.Date(2026, time.June, 1, 10, 0, 0, 0, time.UTC),
		Tag:          "from-checkpoint",
	}

	t.Run("returns_checkpoint_load_error", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.loadCheckpointFn = func(ctx context.Context, runID string) (corerun.Checkpoint, error) {
			return corerun.Checkpoint{}, errors.New("load failed")
		}
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "load failed") {
			t.Fatalf("expected load checkpoint error, got %v", err)
		}
	})

	t.Run("returns_plan_build_error", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow = coreworkflow.WorkflowSpec{
			Name:  "resume-flow",
			Nodes: []coreworkflow.NodeSpec{{ID: "broken", Kind: coreworkflow.NodeKindNoop, DependsOn: []string{"missing"}}},
		}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "depends on unknown node") {
			t.Fatalf("expected plan build error, got %v", err)
		}
	})

	t.Run("returns_create_run_error", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.checkpoints[baseCheckpoint.RunID] = baseCheckpoint
		repo.createRunFn = func(ctx context.Context, meta corerun.RunMetadata) (corerun.RunHandle, error) {
			return corerun.RunHandle{}, errors.New("create run failed")
		}
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "create run failed") {
			t.Fatalf("expected create run error, got %v", err)
		}
	})

	t.Run("returns_open_error", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.checkpoints[baseCheckpoint.RunID] = baseCheckpoint
		events := &testEventSink{openFn: func(path string) error {
			return errors.New("open failed")
		}}
		e := newTestExecutor(repo, events, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "open failed") {
			t.Fatalf("expected open error, got %v", err)
		}
	})

	t.Run("returns_restore_worktree_error", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Worktree.Enabled = true
		checkpoint.Worktree = &corerun.WorktreeCheckpoint{
			Enabled:               true,
			ID:                    "wt-1",
			Name:                  "resume-flow",
			Path:                  filepath.Join(t.TempDir(), "worktree"),
			BaseCommit:            "base-1",
			WorkflowName:          "resume-flow",
			DestinationWorkingDir: t.TempDir(),
		}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		e.svc.Worktrees = nil
		_, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "worktree enabled but no worktree registry") {
			t.Fatalf("expected restore worktree error, got %v", err)
		}
	})

	t.Run("returns_success_when_worktree_metadata_can_be_restored", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Worktree.Enabled = true
		checkpoint.Workflow.Worktree.Provider = ""
		checkpoint.Worktree = &corerun.WorktreeCheckpoint{
			Enabled:               true,
			ID:                    "wt-1",
			Name:                  "resume-flow",
			Path:                  filepath.Join(t.TempDir(), "worktree"),
			BaseCommit:            "",
			WorkflowName:          "",
			DestinationWorkingDir: t.TempDir(),
		}
		if err := os.MkdirAll(checkpoint.Worktree.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		provider := &scriptedWorktreeProvider{statusFn: func(ctx context.Context, wt coreports.Worktree) (coreports.WorktreeStatus, error) {
			return coreports.WorktreeStatus{Clean: true}, nil
		}}
		shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "git rev-parse HEAD" {
				return coreports.ShellResult{Stdout: "dest-head\n", ExitCode: 0}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		e := newTestExecutor(repo, &testEventSink{}, shell, nil, map[string]coreports.WorktreeProvider{"git": provider})
		result, err := e.resume(ctx, ExecutionRequest{ResumeRunID: "resume-1", WorkingDir: t.TempDir()})
		if err != nil {
			t.Fatalf("expected resume success, got %v", err)
		}
		if result.Status != corerun.RunSuccess {
			t.Fatalf("expected success status, got %#v", result)
		}
		if result.RunID != "resume-1" {
			t.Fatalf("expected resumed run id, got %q", result.RunID)
		}
	})
}

func TestShouldCoverResumeErrorBranches(t *testing.T) {
	baseCheckpoint := corerun.Checkpoint{
		RunID:        "resume-x",
		Workflow:     coreworkflow.WorkflowSpec{Name: "resume-flow"},
		WorkflowPath: "workflow.yaml",
		StartedAt:    time.Date(2026, time.June, 1, 10, 0, 0, 0, time.UTC),
	}

	t.Run("returns_error_when_resume_secrets_are_missing", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Secrets = map[string]coreworkflow.SecretSpec{"token": {Env: "MISSING_SECRET", Required: true}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "requires environment variable") {
			t.Fatalf("expected secret loading error, got %v", err)
		}
	})

	t.Run("returns_cancelled_when_resume_context_is_already_done", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Nodes = []coreworkflow.NodeSpec{{ID: "ok", Kind: coreworkflow.NodeKindNoop}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result, err := e.resume(ctx, ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err == nil || result.Status != corerun.RunCancelled {
			t.Fatalf("expected cancelled resume, got result=%#v err=%v", result, err)
		}
	})

	t.Run("returns_waiting_approval_when_resume_reaches_an_approval_node", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Nodes = []coreworkflow.NodeSpec{{ID: "gate", Kind: coreworkflow.NodeKindApproval, Message: "Approve ${run.workflow}?"}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		result, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err != nil || result.Status != corerun.RunWaitingApproval {
			t.Fatalf("expected waiting approval resume, got result=%#v err=%v", result, err)
		}
	})

	t.Run("returns_paused_when_resume_hits_pause_when_fail", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Execution.PauseWhenFail = true
		checkpoint.Workflow.Nodes = []coreworkflow.NodeSpec{{ID: "broken", Kind: coreworkflow.NodeKindBash, Command: "fail"}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "fail" {
				return coreports.ShellResult{ExitCode: 1, Stderr: "boom"}, nil
			}
			if req.Command == "git rev-parse HEAD" {
				return coreports.ShellResult{Stdout: "head\n", ExitCode: 0}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		e := newTestExecutor(repo, &testEventSink{}, shell, nil, nil)
		result, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err != nil || result.Status != corerun.RunPaused {
			t.Fatalf("expected paused resume, got result=%#v err=%v", result, err)
		}
	})

	t.Run("returns_failed_when_resume_hits_an_unpaused_failure", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Nodes = []coreworkflow.NodeSpec{{ID: "broken", Kind: coreworkflow.NodeKindBash, Command: "fail"}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "fail" {
				return coreports.ShellResult{ExitCode: 1, Stderr: "boom"}, nil
			}
			if req.Command == "git rev-parse HEAD" {
				return coreports.ShellResult{Stdout: "head\n", ExitCode: 0}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		e := newTestExecutor(repo, &testEventSink{}, shell, nil, nil)
		result, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err == nil || result.Status != corerun.RunFailed {
			t.Fatalf("expected failed resume, got result=%#v err=%v", result, err)
		}
	})

	t.Run("returns_error_when_resume_checkpoint_save_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		checkpoint := baseCheckpoint
		checkpoint.Workflow.Nodes = []coreworkflow.NodeSpec{{ID: "ok", Kind: coreworkflow.NodeKindNoop}}
		repo.checkpoints[checkpoint.RunID] = checkpoint
		repo.saveCheckpointFn = func(ctx context.Context, checkpoint corerun.Checkpoint) error {
			return errors.New("checkpoint save failed")
		}
		e := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		_, err := e.resume(context.Background(), ExecutionRequest{ResumeRunID: checkpoint.RunID, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "checkpoint save failed") {
			t.Fatalf("expected checkpoint save error, got %v", err)
		}
	})
}

func TestShouldCoverExecuteNodesErrorBranches(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Name: "branch-flow"},
		Order:    []string{"when-fail", "after-fail", "approval-fail", "goto-fail", "final"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"when-fail": {
				Spec: coreworkflow.NodeSpec{ID: "when-fail", Kind: coreworkflow.NodeKindNoop, When: "1", ContinueOnError: true},
			},
			"after-fail": {
				Spec: coreworkflow.NodeSpec{ID: "after-fail", Kind: coreworkflow.NodeKindNoop},
			},
			"approval-fail": {
				Spec: coreworkflow.NodeSpec{ID: "approval-fail", Kind: coreworkflow.NodeKindApproval, Message: "Approve ${run.workflow + }", ContinueOnError: true},
			},
			"goto-fail": {
				Spec: coreworkflow.NodeSpec{ID: "goto-fail", Kind: coreworkflow.NodeKindNoop, GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "missing"}, ContinueOnError: true},
			},
			"final": {
				Spec: coreworkflow.NodeSpec{ID: "final", Kind: coreworkflow.NodeKindNoop},
			},
		},
	}
	state := newExecutionState("nodes-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.global = semaphore.NewWeighted(1)

	if err := executor.executeNodes(context.Background(), state, plan, 0); err != nil {
		t.Fatalf("executeNodes failed: %v", err)
	}
	if got := state.results["when-fail"]; got.Status != corerun.NodeFailed {
		t.Fatalf("expected when-fail node failure, got %#v", got)
	}
	if got := state.results["after-fail"]; got.Status != corerun.NodeSkipped || got.Error != "run already failed" {
		t.Fatalf("expected skip-after-failure branch, got %#v", got)
	}
	if got := state.results["approval-fail"]; got.Status != corerun.NodeFailed || !strings.Contains(got.Error, "template expression") {
		t.Fatalf("expected approval template error, got %#v", got)
	}
	if got := state.results["goto-fail"]; got.Status != corerun.NodeFailed || !strings.Contains(got.Error, "unknown go_to_if target") {
		t.Fatalf("expected go_to_if target error, got %#v", got)
	}
	if got := state.results["final"]; got.Status != corerun.NodeSkipped {
		t.Fatalf("expected final node to be skipped after failure, got %#v", got)
	}
	if !state.failed {
		t.Fatal("expected state to remain failed after branch execution")
	}
	if len(repo.savedCheckpoints) == 0 {
		t.Fatal("expected checkpoints to be saved")
	}

	t.Run("rejects_invalid_cursor", func(t *testing.T) {
		state := newExecutionState("nodes-2", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, -1); err == nil || !strings.Contains(err.Error(), "outside execution plan") {
			t.Fatalf("expected invalid cursor error, got %v", err)
		}
	})

	t.Run("returns_context_error_before_looping", func(t *testing.T) {
		state := newExecutionState("nodes-3", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "ctx-flow"}, Order: []string{"n1"}, Nodes: map[string]coreworkflow.PlannedNode{"n1": {Spec: coreworkflow.NodeSpec{ID: "n1", Kind: coreworkflow.NodeKindNoop}}}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := executor.executeNodes(ctx, state, state.plan, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context canceled error, got %v", err)
		}
	})
}

func TestShouldReturnExecuteNodesErrorsWhenFailureBranchesStopExecution(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	// The bare `return errRunWaitingApproval` branch in executeNodes is not
	// reachable here because requestApproval always returns the sentinel error
	// that carries the waiting-approval state.

	t.Run("returns_waiting_approval_when_approval_request_is_persisted_successfully", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "approval-wait"},
			Order:    []string{"gate"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"gate": {Spec: coreworkflow.NodeSpec{ID: "gate", Kind: coreworkflow.NodeKindApproval, Message: "Approve ${run.workflow}?"}},
			},
		}
		state := newExecutionState("approval-wait", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)

		err := executor.executeNodes(context.Background(), state, plan, 0)
		if !errors.Is(err, errRunWaitingApproval) {
			t.Fatalf("expected waiting approval sentinel, got %v", err)
		}
		if state.approvalNodeID != "gate" || state.approvalMessage != "Approve approval-wait?" {
			t.Fatalf("expected approval metadata to be recorded, got node=%q message=%q", state.approvalNodeID, state.approvalMessage)
		}
		if len(repo.savedCheckpoints) == 0 {
			t.Fatal("expected approval checkpoint to be persisted")
		}
	})

	t.Run("when_expression_error_is_returned_when_continue_on_error_is_disabled", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "when-error"},
			Order:    []string{"broken"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"broken": {Spec: coreworkflow.NodeSpec{ID: "broken", Kind: coreworkflow.NodeKindNoop, When: "1"}},
			},
		}
		state := newExecutionState("when-error", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); err == nil || !strings.Contains(err.Error(), "when failed") {
			t.Fatalf("expected when error to stop execution, got %v", err)
		}
	})

	t.Run("approval_expression_error_is_returned_when_continue_on_error_is_disabled", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "approval-error"},
			Order:    []string{"gate"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"gate": {Spec: coreworkflow.NodeSpec{ID: "gate", Kind: coreworkflow.NodeKindApproval, Message: "Approve ${run.workflow + }"}},
			},
		}
		state := newExecutionState("approval-error", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); err == nil || !strings.Contains(err.Error(), "approval failed") {
			t.Fatalf("expected approval error to stop execution, got %v", err)
		}
	})

	t.Run("returns_checkpoint_error_when_initial_checkpoint_persistence_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.saveCheckpointFn = func(ctx context.Context, checkpoint corerun.Checkpoint) error {
			return errors.New("checkpoint failed")
		}
		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "checkpoint-error"},
			Order:    []string{"ok"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"ok": {Spec: coreworkflow.NodeSpec{ID: "ok", Kind: coreworkflow.NodeKindNoop}},
			},
		}
		state := newExecutionState("checkpoint-error", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); err == nil || !strings.Contains(err.Error(), "checkpoint failed") {
			t.Fatalf("expected checkpoint persistence error, got %v", err)
		}
	})

	t.Run("pauses_when_when_expression_fails_and_pause_when_fail_is_enabled", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "when-pause", Execution: coreworkflow.ExecutionSpec{PauseWhenFail: true}},
			Order:    []string{"broken"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"broken": {Spec: coreworkflow.NodeSpec{ID: "broken", Kind: coreworkflow.NodeKindNoop, When: "1"}},
			},
		}
		state := newExecutionState("when-pause", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); !errors.Is(err, errRunPaused) {
			t.Fatalf("expected pause when when-expression fails, got %v", err)
		}
	})

	t.Run("pauses_when_approval_expression_fails_and_pause_when_fail_is_enabled", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "approval-pause", Execution: coreworkflow.ExecutionSpec{PauseWhenFail: true}},
			Order:    []string{"gate"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"gate": {Spec: coreworkflow.NodeSpec{ID: "gate", Kind: coreworkflow.NodeKindApproval, Message: "Approve ${run.workflow + }"}},
			},
		}
		state := newExecutionState("approval-pause", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); !errors.Is(err, errRunPaused) {
			t.Fatalf("expected pause when approval fails, got %v", err)
		}
	})

	t.Run("pauses_when_go_to_if_expression_fails_and_pause_when_fail_is_enabled", func(t *testing.T) {
		plan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "goto-pause", Execution: coreworkflow.ExecutionSpec{PauseWhenFail: true}},
			Order:    []string{"jump"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"jump": {Spec: coreworkflow.NodeSpec{ID: "jump", Kind: coreworkflow.NodeKindNoop, GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "missing"}}},
			},
		}
		state := newExecutionState("goto-pause", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		if err := executor.executeNodes(context.Background(), state, plan, 0); !errors.Is(err, errRunPaused) {
			t.Fatalf("expected pause when go_to_if fails, got %v", err)
		}
	})
}

func TestShouldCoverPauseAndApprovalErrorBranches(t *testing.T) {
	ctx := context.Background()
	repo := newTestRunRepository(t.TempDir())
	repo.saveCheckpointFn = func(ctx context.Context, checkpoint corerun.Checkpoint) error {
		return errors.New("checkpoint write failed")
	}
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("pause-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "pause-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.cursor = 3

	t.Run("pause_on_failure_returns_checkpoint_error", func(t *testing.T) {
		if err := executor.pauseOnFailure(ctx, state, 3, "node-1"); err == nil || !strings.Contains(err.Error(), "checkpoint write failed") {
			t.Fatalf("expected checkpoint error, got %v", err)
		}
	})

	t.Run("pause_manual_returns_checkpoint_error", func(t *testing.T) {
		if err := executor.pauseManual(ctx, state, 3); err == nil || !strings.Contains(err.Error(), "checkpoint write failed") {
			t.Fatalf("expected checkpoint error, got %v", err)
		}
	})

	t.Run("request_approval_returns_render_error", func(t *testing.T) {
		if err := executor.requestApproval(ctx, state, 0, coreworkflow.NodeSpec{ID: "gate", Message: "Approve ${run.workflow + }"}); err == nil || !strings.Contains(err.Error(), "template expression") {
			t.Fatalf("expected template render error, got %v", err)
		}
	})

	t.Run("request_approval_returns_checkpoint_error", func(t *testing.T) {
		if err := executor.requestApproval(ctx, state, 0, coreworkflow.NodeSpec{ID: "gate", Message: "Approve ${run.workflow}?"}); err == nil || !strings.Contains(err.Error(), "checkpoint write failed") {
			t.Fatalf("expected checkpoint error, got %v", err)
		}
	})
}

func TestExecuteNodesPausesWhenV2ProviderPolicyRequestsPause(t *testing.T) {
	provider := &restartingAgentV2Provider{}
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, nil, nil, nil)
	executor.svc.AgentV2 = coreports.NewStaticAgentV2ProviderRegistry(map[string]coreports.AgentV2Provider{"v2": provider})
	plan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{Version: "2", Name: "v2-pause"},
		Order:    []string{"agent"},
		Nodes: map[string]coreworkflow.PlannedNode{
			"agent": {Spec: coreworkflow.NodeSpec{ID: "agent", Kind: coreworkflow.NodeKindAgent, Provider: "v2", Prompt: "hello", Resilience: &coreworkflow.ResilienceSpec{OnProcessDead: coreworkflow.ResiliencePause}}},
		},
	}
	state := newExecutionState("v2-pause", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.baseWorkingDir = t.TempDir()
	state.global = semaphore.NewWeighted(1)
	if err := executor.executeNodes(context.Background(), state, plan, 0); !errors.Is(err, errRunPaused) {
		t.Fatalf("expected paused run, got %v", err)
	}
	if state.pauseReason != corerun.PauseReasonUnhealthyProvider {
		t.Fatalf("pause reason = %q", state.pauseReason)
	}
}

func TestShouldCoverResolveGoToIfBranches(t *testing.T) {
	executor := &Executor{}
	plan := coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "goto-flow"}}
	state := newExecutionState("goto-1", plan, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	indexByID := map[string]int{"start": 0, "target": 1}
	state.index = nil
	state.total = nil

	tests := []struct {
		name      string
		node      coreworkflow.NodeSpec
		wantJump  int
		wantError string
	}{
		{name: "nil_go_to_if", node: coreworkflow.NodeSpec{ID: "start"}, wantJump: -1},
		{name: "condition_false", node: coreworkflow.NodeSpec{ID: "start", GoToIf: &coreworkflow.GoToIfSpec{When: "false", Target: "target"}}, wantJump: -1},
		{name: "condition_true_and_target_exists", node: coreworkflow.NodeSpec{ID: "target", GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "start"}}, wantJump: 0},
		{name: "condition_type_error", node: coreworkflow.NodeSpec{ID: "start", GoToIf: &coreworkflow.GoToIfSpec{When: "1", Target: "start"}}, wantJump: -1, wantError: "returned int, want bool"},
		{name: "missing_target", node: coreworkflow.NodeSpec{ID: "start", GoToIf: &coreworkflow.GoToIfSpec{When: "true", Target: "missing"}}, wantJump: -1, wantError: "unknown go_to_if target"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			jump, err := executor.resolveGoToIf(tc.node, state, indexByID)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected error %q, got %v", tc.wantError, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if jump != tc.wantJump {
				t.Fatalf("expected jump %d, got %d", tc.wantJump, jump)
			}
		})
	}
}

func TestShouldCoverFanOutErrorBranches(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	newState := func() *ExecutionState {
		state := newExecutionState("fanout-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "fanout-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		return state
	}

	t.Run("returns_cancelled_when_fail_fast_is_enabled_and_context_is_already_done", func(t *testing.T) {
		state := newState()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result := executor.executeFanOut(ctx, state, coreworkflow.NodeSpec{ID: "fanout"}, []any{"a"}, 1, true, []string{"cancel"}, []string{"final"}, nil, func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
			return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeSuccess, Output: item}
		})
		if result.Status != corerun.NodeCancelled {
			t.Fatalf("expected cancelled result, got %#v", result)
		}
		if len(result.Outputs) != 1 {
			t.Fatalf("expected one output slot, got %#v", result.Outputs)
		}
	})

	t.Run("returns_cancelled_when_acquire_fails_before_any_item_starts", func(t *testing.T) {
		state := newState()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result := executor.executeFanOut(ctx, state, coreworkflow.NodeSpec{ID: "fanout"}, []any{"a"}, 1, false, nil, nil, nil, func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
			return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeSuccess, Output: item}
		})
		if result.Status != corerun.NodeCancelled || !strings.Contains(result.Error, "context canceled") {
			t.Fatalf("expected acquire cancellation, got %#v", result)
		}
	})

	t.Run("returns_failed_when_fail_fast_is_disabled_and_an_item_fails", func(t *testing.T) {
		state := newState()
		result := executor.executeFanOut(context.Background(), state, coreworkflow.NodeSpec{ID: "fanout"}, []any{"bad", "good"}, 1, false, nil, nil, nil, func(ctx context.Context, index int, item any, instanceID string) corerun.NodeResult {
			if index == 0 {
				return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeFailed, Error: "boom"}
			}
			return corerun.NodeResult{RunID: state.runID, NodeID: "fanout", InstanceID: instanceID, Status: corerun.NodeSuccess, Output: item}
		})
		if result.Status != corerun.NodeFailed {
			t.Fatalf("expected failed fan-out result, got %#v", result)
		}
		if result.Error != "boom" {
			t.Fatalf("expected aggregated error, got %#v", result)
		}
		if state.firstError() != "boom" {
			t.Fatalf("expected first error to be recorded, got %q", state.firstError())
		}
	})
}

func TestShouldCoverInvalidFanOutAndExpansionConfigurations(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("expand-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "expand-flow"}}, map[string]any{"items": []any{"one", "two"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.global = semaphore.NewWeighted(1)

	t.Run("map_returns_error_when_for_each_cannot_be_converted_to_slice", func(t *testing.T) {
		result := executor.executeMap(context.Background(), state, coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${42}"})
		if result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "want array") {
			t.Fatalf("expected for_each conversion failure, got %#v", result)
		}
	})

	t.Run("map_returns_error_when_max_items_is_exceeded", func(t *testing.T) {
		result := executor.executeMap(context.Background(), state, coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${inputs.items}", MaxItems: 1})
		if result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "max_items") {
			t.Fatalf("expected max_items failure, got %#v", result)
		}
	})

	t.Run("map_returns_error_when_nested_plan_is_missing", func(t *testing.T) {
		result := executor.executeMap(context.Background(), state, coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${inputs.items}", MaxItems: 3})
		if result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "missing nested plan") {
			t.Fatalf("expected missing child plan failure, got %#v", result)
		}
	})

	t.Run("map_returns_timeout_when_child_execution_exceeds_context_deadline", func(t *testing.T) {
		childPlan := &coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "expand-flow/batch"},
			Order:    []string{"child"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"child": {Spec: coreworkflow.NodeSpec{ID: "child", Kind: coreworkflow.NodeKindBash, Command: "sleep"}},
			},
		}
		mapPlan := coreworkflow.ExecutionPlan{
			Workflow: coreworkflow.WorkflowSpec{Name: "expand-flow"},
			Nodes: map[string]coreworkflow.PlannedNode{
				"batch": {Spec: coreworkflow.NodeSpec{ID: "batch", Kind: coreworkflow.NodeKindMap, ForEach: "${inputs.items}", MaxItems: 3}, ChildPlan: childPlan},
			},
		}
		state := newExecutionState("expand-timeout", mapPlan, map[string]any{"items": []any{"one"}}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
		state.global = semaphore.NewWeighted(1)
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		timedShell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			<-ctx.Done()
			return coreports.ShellResult{}, ctx.Err()
		}}
		timedExecutor := newTestExecutor(newTestRunRepository(t.TempDir()), &testEventSink{}, timedShell, nil, nil)
		result := timedExecutor.executeMap(ctx, state, mapPlan.Nodes["batch"].Spec)
		if result.Status != corerun.NodeTimeout {
			t.Fatalf("expected timeout result, got %#v", result)
		}
		if state.firstError() == "" {
			t.Fatal("expected first error to be recorded")
		}
	})

	t.Run("expanded_returns_error_when_for_each_cannot_be_converted_to_slice", func(t *testing.T) {
		result := executor.executeExpanded(context.Background(), state, coreworkflow.NodeSpec{ID: "each", Kind: coreworkflow.NodeKindTransform, ForEach: "${42}"})
		if result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "want array") {
			t.Fatalf("expected expanded for_each conversion failure, got %#v", result)
		}
	})

	t.Run("expanded_returns_error_when_max_items_is_exceeded", func(t *testing.T) {
		result := executor.executeExpanded(context.Background(), state, coreworkflow.NodeSpec{ID: "each", Kind: coreworkflow.NodeKindTransform, ForEach: "${inputs.items}", MaxItems: 1})
		if result.Status != corerun.NodeFailed || !strings.Contains(result.Error, "max_items") {
			t.Fatalf("expected expanded max_items failure, got %#v", result)
		}
	})

	t.Run("expanded_includes_max_items_when_within_limit", func(t *testing.T) {
		result := executor.executeExpanded(context.Background(), state, coreworkflow.NodeSpec{ID: "each", Kind: coreworkflow.NodeKindNoop, ForEach: "${inputs.items}", MaxItems: 3})
		if result.Status != corerun.NodeSuccess {
			t.Fatalf("expected successful expanded fan-out, got %#v", result)
		}
	})
}

func TestShouldRejectExecuteAttemptWhenGlobalSemaphoreCannotBeAcquired(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, nil)
	state := newExecutionState("attempt-1", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "attempt-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.global = semaphore.NewWeighted(0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result := executor.executeAttempt(ctx, state, coreworkflow.NodeSpec{ID: "node", Kind: coreworkflow.NodeKindNoop}, "", nil, nil, nil, 1)
	if result.Status != corerun.NodeCancelled {
		t.Fatalf("expected cancelled attempt, got %#v", result)
	}
	if !strings.Contains(result.Error, "context canceled") {
		t.Fatalf("expected acquire cancellation error, got %#v", result)
	}
}

func TestShouldMarkAttemptCancelledWhenDispatchFailsAfterCancellation(t *testing.T) {
	repo := newTestRunRepository(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
		cancel()
		return coreports.ShellResult{Stdout: "", Stderr: "boom", ExitCode: 1}, errors.New("boom")
	}}
	executor := newTestExecutor(repo, &testEventSink{}, shell, nil, nil)
	state := newExecutionState("attempt-2", coreworkflow.ExecutionPlan{Workflow: coreworkflow.WorkflowSpec{Name: "attempt-flow"}}, map[string]any{}, map[string]any{}, corerun.NewSecretMasker(map[string]any{}), time.Now())
	state.global = semaphore.NewWeighted(1)
	result := executor.executeAttempt(ctx, state, coreworkflow.NodeSpec{ID: "shell", Kind: coreworkflow.NodeKindBash, Command: "fail"}, "", nil, nil, nil, 1)
	if result.Status != corerun.NodeCancelled {
		t.Fatalf("expected cancelled result, got %#v", result)
	}
	if !strings.Contains(result.Error, "boom") {
		t.Fatalf("expected dispatch error, got %#v", result)
	}
}

func TestShouldCoverExecuteErrorBranches(t *testing.T) {
	basePlan := coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Version: "1",
			Name:    "execute-flow",
			Nodes:   []coreworkflow.NodeSpec{{ID: "ok", Kind: coreworkflow.NodeKindNoop}},
		},
		Order: []string{"ok"},
		Nodes: map[string]coreworkflow.PlannedNode{"ok": {Spec: coreworkflow.NodeSpec{ID: "ok", Kind: coreworkflow.NodeKindNoop}}},
	}

	t.Run("generates_a_run_id_when_the_request_does_not_specify_one", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		plan := basePlan
		plan.Workflow.Secrets = map[string]coreworkflow.SecretSpec{"token": {Env: "MISSING_SECRET", Required: true}}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: events, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{Plan: plan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "requires environment variable") {
			t.Fatalf("expected secret loading failure, got %v", err)
		}
		if len(repo.createdRuns) != 0 {
			t.Fatalf("expected execution to fail before run creation, got %#v", repo.createdRuns)
		}
	})

	t.Run("returns_error_when_create_run_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.createRunFn = func(ctx context.Context, meta corerun.RunMetadata) (corerun.RunHandle, error) {
			return corerun.RunHandle{}, errors.New("create failed")
		}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: basePlan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "create failed") {
			t.Fatalf("expected create failure, got %v", err)
		}
	})

	t.Run("returns_error_when_save_workflow_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		repo.saveWorkflowFn = func(ctx context.Context, runID string, sourcePath string, normalized any, plan any) error {
			return errors.New("save workflow failed")
		}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: basePlan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "save workflow failed") {
			t.Fatalf("expected save workflow failure, got %v", err)
		}
	})

	t.Run("returns_error_when_event_open_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{openFn: func(path string) error { return errors.New("open failed") }}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: events, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: basePlan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "open failed") {
			t.Fatalf("expected open failure, got %v", err)
		}
	})

	t.Run("returns_error_when_the_initial_checkpoint_cannot_be_saved", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		callCount := 0
		repo.saveCheckpointFn = func(ctx context.Context, checkpoint corerun.Checkpoint) error {
			callCount++
			if callCount == 1 {
				return errors.New("checkpoint failed")
			}
			return nil
		}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: basePlan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "checkpoint failed") {
			t.Fatalf("expected checkpoint failure, got %v", err)
		}
	})

	t.Run("returns_error_when_before_run_hook_fails", func(t *testing.T) {
		plan := basePlan
		plan.Workflow.Hooks = []coreworkflow.HookSpec{{Phase: string(coreworkflow.HookPhaseBeforeRun), Kind: "shell", Command: "fail"}}
		shell := &scriptedShellRunner{runFn: func(ctx context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "fail" {
				return coreports.ShellResult{ExitCode: 1, Stderr: "hook failed"}, nil
			}
			return coreports.ShellResult{ExitCode: 0}, nil
		}}
		repo := newTestRunRepository(t.TempDir())
		_, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: shell, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: plan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "command exited with code 1") {
			t.Fatalf("expected hook failure, got %v", err)
		}
	})

	t.Run("returns_failed_result_when_worktree_setup_fails", func(t *testing.T) {
		plan := basePlan
		plan.Workflow.Worktree.Enabled = true
		repo := newTestRunRepository(t.TempDir())
		result, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: &scriptedShellRunner{}, Worktrees: nil}, ExecutionRequest{RunID: "run-1", Plan: plan, WorkingDir: t.TempDir()})
		if err == nil || result.Status != corerun.RunFailed {
			t.Fatalf("expected failed execution, got result=%#v err=%v", result, err)
		}
		if !strings.Contains(result.FailureReason, "no worktree registry") {
			t.Fatalf("expected worktree error in failure reason, got %q", result.FailureReason)
		}
	})

	t.Run("returns_error_when_second_checkpoint_save_fails", func(t *testing.T) {
		repo := newTestRunRepository(t.TempDir())
		callCount := 0
		repo.saveCheckpointFn = func(ctx context.Context, checkpoint corerun.Checkpoint) error {
			callCount++
			if callCount == 2 {
				return errors.New("second checkpoint failed")
			}
			return nil
		}
		_, err := Execute(context.Background(), Services{Runs: repo, Events: &testEventSink{}, Shell: &scriptedShellRunner{}, Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}, ExecutionRequest{RunID: "run-1", Plan: basePlan, WorkingDir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "second checkpoint failed") {
			t.Fatalf("expected second checkpoint failure, got %v", err)
		}
	})
}
