package handlers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func worktreeTestPlan(onConflict string) coreworkflow.ExecutionPlan {
	return coreworkflow.ExecutionPlan{
		Workflow: coreworkflow.WorkflowSpec{
			Name: "worktree-flow",
			Worktree: coreworkflow.WorktreeSpec{
				Enabled: true,
				Merge:   coreworkflow.WorktreeMergeSpec{OnConflict: onConflict},
			},
		},
	}
}

func newWorktreeTestState(plan coreworkflow.ExecutionPlan, destinationDir, worktreeDir string) *ExecutionState {
	state := newExecutionState(
		"wt-run",
		plan,
		map[string]any{},
		map[string]any{},
		corerun.NewSecretMasker(map[string]any{}),
		time.Date(2026, time.June, 5, 12, 0, 0, 0, time.UTC),
	)
	state.worktreeEnabled = true
	state.worktreeProvider = "git"
	state.worktreeAgentProvider = "codex"
	state.worktree = coreports.Worktree{
		ID:           "wt-1",
		Name:         plan.Workflow.Name,
		Path:         worktreeDir,
		Branch:       "feature",
		BaseCommit:   "base-1",
		WorkflowName: plan.Workflow.Name,
	}
	state.worktreePath = worktreeDir
	state.destinationWorkingDir = destinationDir
	state.baseWorkingDir = worktreeDir
	state.worktreeBaseCommit = "base-1"
	return state
}

func TestShouldCoverFinalizeWorktreeBranches(t *testing.T) {
	ctx := context.Background()
	baseDir := t.TempDir()
	destinationDir := filepath.Join(baseDir, "destination")
	worktreeDir := filepath.Join(baseDir, "worktree")

	if err := os.MkdirAll(destinationDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("should_return_merged_metadata_when_apply_succeeds", func(t *testing.T) {
		plan := worktreeTestPlan("")
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		headCalls := 0
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse HEAD":
				headCalls++
				if headCalls == 1 {
					return coreports.ShellResult{Stdout: "before-head\n", ExitCode: 0}, nil
				}
				return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/a.txt b/a.txt\n",
					Files: []coreports.FileChange{
						{Path: "z.txt", Status: "M", OldPath: "old-z.txt"},
						{Path: "a.txt", Status: "A"},
					},
					Commands: []coreports.GitCommand{{Command: "git diff --name-only", ExitCode: 0}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:  true,
					Commands: []coreports.GitCommand{{Command: "git apply", ExitCode: 0}},
				}, nil
			},
		}

		executor := newTestExecutor(repo, events, shell, nil, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		meta, err := executor.finalizeWorktree(ctx, state)
		if err != nil {
			t.Fatalf("finalizeWorktree failed: %v", err)
		}
		if meta.MergeStatus != corerun.WorktreeMergeMerged {
			t.Fatalf("expected merged status, got %#v", meta)
		}
		if meta.DestinationCommitBefore != "before-head" || meta.DestinationCommitAfter != "after-head" {
			t.Fatalf("expected commit tracking around merge, got %#v", meta)
		}
		if got := meta.ChangedFiles; !reflect.DeepEqual(got, []corerun.WorktreeChangedFile{
			{Path: "a.txt", Status: "A"},
			{Path: "z.txt", Status: "M", OldPath: "old-z.txt"},
		}) {
			t.Fatalf("expected sorted changed files, got %#v", got)
		}
		if len(events.events) == 0 || events.events[len(events.events)-1].Type != "worktree.merged" {
			t.Fatalf("expected merge event, got %#v", events.events)
		}
		if len(repo.savedArtifacts) == 0 {
			t.Fatal("expected worktree artifacts to be saved")
		}
		foundMergeLog := false
		for _, saved := range repo.savedArtifacts {
			if saved.art.ID == "worktree/merge.log" {
				foundMergeLog = true
			}
		}
		if !foundMergeLog {
			t.Fatalf("expected merge log artifact, got %#v", repo.savedArtifacts)
		}
	})

	t.Run("should_return_conflict_metadata_when_apply_conflicts_without_agent_resolution", func(t *testing.T) {
		plan := worktreeTestPlan("")
		repo := newTestRunRepository(t.TempDir())
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
					Commands:  []coreports.GitCommand{{Command: "git apply", ExitCode: 1}},
				}, nil
			},
		}

		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		meta, err := executor.finalizeWorktree(ctx, state)
		if err != nil {
			t.Fatalf("finalizeWorktree failed: %v", err)
		}
		if meta.MergeStatus != corerun.WorktreeMergeConflict {
			t.Fatalf("expected conflict status, got %#v", meta)
		}
		if got := meta.Conflicts; !reflect.DeepEqual(got, []corerun.WorktreeConflict{{Path: "file.txt", Reason: "conflict"}}) {
			t.Fatalf("expected conflict details, got %#v", got)
		}
		if meta.AgentResolutionStatus != corerun.WorktreeAgentResolutionNotAttempted {
			t.Fatalf("expected no agent resolution, got %#v", meta)
		}
		if len(repo.savedArtifacts) == 0 {
			t.Fatal("expected worktree artifacts to be saved")
		}
		foundConflicts := false
		for _, saved := range repo.savedArtifacts {
			if saved.art.ID == "worktree/conflicts.json" {
				foundConflicts = true
			}
		}
		if !foundConflicts {
			t.Fatalf("expected conflicts artifact, got %#v", repo.savedArtifacts)
		}
	})

	t.Run("should_return_merged_metadata_when_agent_resolution_succeeds_after_conflict", func(t *testing.T) {
		plan := worktreeTestPlan("agent")
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		headCalls := 0
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse HEAD":
				headCalls++
				switch headCalls {
				case 1, 2:
					return coreports.ShellResult{Stdout: "before-head\n", ExitCode: 0}, nil
				case 3, 4:
					return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
				default:
					return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
				}
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: " M file.txt\n", ExitCode: 0}, nil
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git diff --cached --name-only", "git diff --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
					Commands:  []coreports.GitCommand{{Command: "git apply", ExitCode: 1}},
				}, nil
			},
		}
		agent := &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}

		executor := newTestExecutor(repo, events, shell, map[string]coreports.AgentProvider{"codex": agent}, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		meta, err := executor.finalizeWorktree(ctx, state)
		if err != nil {
			t.Fatalf("finalizeWorktree failed: %v", err)
		}
		if meta.MergeStatus != corerun.WorktreeMergeMerged {
			t.Fatalf("expected merged status after resolution, got %#v", meta)
		}
		if meta.AgentResolutionStatus != corerun.WorktreeAgentResolutionResolved {
			t.Fatalf("expected resolved agent status, got %#v", meta)
		}
		if meta.AgentResolutionProvider != "codex" {
			t.Fatalf("expected default agent provider, got %#v", meta)
		}
		if meta.Conflicts != nil {
			t.Fatalf("expected conflicts to be cleared, got %#v", meta)
		}
		if len(events.events) == 0 || events.events[len(events.events)-1].Type != "worktree.merged" {
			t.Fatalf("expected merge event, got %#v", events.events)
		}
	})

	t.Run("should_return_error_when_merge_fails_and_agent_resolution_is_missing", func(t *testing.T) {
		plan := worktreeTestPlan("agent")
		repo := newTestRunRepository(t.TempDir())
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
				}, errors.New("merge failed")
			},
		}

		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, map[string]coreports.AgentProvider{}, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		_, err := executor.finalizeWorktree(ctx, state)
		if err == nil || !strings.Contains(err.Error(), "worktree resolution failed") {
			t.Fatalf("expected resolution failure, got %v", err)
		}
	})

	t.Run("should_return_conflict_metadata_when_merge_fails_without_agent_resolution", func(t *testing.T) {
		plan := worktreeTestPlan("")
		repo := newTestRunRepository(t.TempDir())
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
				}, errors.New("merge failed")
			},
		}

		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, nil, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		meta, err := executor.finalizeWorktree(ctx, state)
		if err != nil {
			t.Fatalf("finalizeWorktree failed: %v", err)
		}
		if meta.MergeStatus != corerun.WorktreeMergeConflict {
			t.Fatalf("expected conflict status, got %#v", meta)
		}
		if meta.AgentResolutionStatus != corerun.WorktreeAgentResolutionNotAttempted {
			t.Fatalf("expected no agent resolution, got %#v", meta)
		}
	})

	t.Run("should_return_error_when_conflict_resolution_agent_is_missing", func(t *testing.T) {
		plan := worktreeTestPlan("agent")
		repo := newTestRunRepository(t.TempDir())
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
				}, nil
			},
		}

		executor := newTestExecutor(repo, &testEventSink{}, &scriptedShellRunner{}, map[string]coreports.AgentProvider{}, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		_, err := executor.finalizeWorktree(ctx, state)
		if err == nil || !strings.Contains(err.Error(), "worktree resolution failed") {
			t.Fatalf("expected conflict resolution failure, got %v", err)
		}
	})

	t.Run("should_return_merged_metadata_when_nonrecoverable_error_is_resolved_by_agent", func(t *testing.T) {
		plan := worktreeTestPlan("agent")
		repo := newTestRunRepository(t.TempDir())
		events := &testEventSink{}
		headCalls := 0
		shell := &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse HEAD":
				headCalls++
				switch headCalls {
				case 1:
					return coreports.ShellResult{Stdout: "before-head\n", ExitCode: 0}, nil
				case 2:
					return coreports.ShellResult{Stdout: "before-head\n", ExitCode: 0}, nil
				case 3:
					return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
				default:
					return coreports.ShellResult{Stdout: "after-head\n", ExitCode: 0}, nil
				}
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: " M file.txt\n", ExitCode: 0}, nil
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git diff --cached --name-only", "git diff --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}
		provider := &scriptedWorktreeProvider{
			statusFn: func(context.Context, coreports.Worktree) (coreports.WorktreeStatus, error) {
				return coreports.WorktreeStatus{Clean: false}, nil
			},
			diffFn: func(context.Context, coreports.Worktree) (coreports.ChangeSet, error) {
				return coreports.ChangeSet{
					Empty: false,
					Diff:  "diff --git a/file.txt b/file.txt\n",
					Files: []coreports.FileChange{{Path: "file.txt", Status: "M"}},
				}, nil
			},
			applyFn: func(context.Context, coreports.ApplyWorktreeRequest) (coreports.MergeResult, error) {
				return coreports.MergeResult{
					Success:   false,
					Conflicts: []coreports.Conflict{{Path: "file.txt", Reason: "conflict"}},
				}, errors.New("merge failed")
			},
		}
		agent := &mockAgentProvider{result: coreports.AgentResult{Text: "resolved"}}

		executor := newTestExecutor(repo, events, shell, map[string]coreports.AgentProvider{"codex": agent}, map[string]coreports.WorktreeProvider{"git": provider})
		state := newWorktreeTestState(plan, destinationDir, worktreeDir)

		meta, err := executor.finalizeWorktree(ctx, state)
		if err != nil {
			t.Fatalf("finalizeWorktree failed: %v", err)
		}
		if meta.MergeStatus != corerun.WorktreeMergeMerged {
			t.Fatalf("expected merged status after resolution, got %#v", meta)
		}
		if meta.AgentResolutionStatus != corerun.WorktreeAgentResolutionResolved {
			t.Fatalf("expected resolved agent status, got %#v", meta)
		}
		if len(events.events) == 0 || events.events[len(events.events)-1].Type != "worktree.merged" {
			t.Fatalf("expected merge event, got %#v", events.events)
		}
	})
}

func TestShouldCoverValidateDestinationAndCleanupBranches(t *testing.T) {
	ctx := context.Background()
	workingDir := t.TempDir()
	plan := worktreeTestPlan("")

	t.Run("should_return_error_when_shell_or_working_dir_is_unavailable", func(t *testing.T) {
		if _, _, err := (&Executor{}).validateDestinationAfterResolution(ctx, "", "", ""); err == nil {
			t.Fatal("expected unavailable shell error")
		}
		if _, _, err := (&Executor{}).destinationPorcelainStatus(ctx, ""); err == nil {
			t.Fatal("expected unavailable shell error")
		}
	})

	t.Run("should_return_error_when_git_state_command_fails_with_exit_minus_one", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			if req.Command == "git rev-parse --verify MERGE_HEAD" {
				return coreports.ShellResult{ExitCode: -1}, errors.New("state validation failed")
			}
			return coreports.ShellResult{ExitCode: 1}, nil
		}}}}
		if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "failed to validate git state") {
			t.Fatalf("expected git state failure, got %v", err)
		}
	})

	t.Run("should_return_error_when_destination_status_command_fails_with_exit_minus_one", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git status --porcelain=v1":
				return coreports.ShellResult{ExitCode: -1}, errors.New("status validation failed")
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}}}
		if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "failed to validate destination status") {
			t.Fatalf("expected destination status failure, got %v", err)
		}
	})

	t.Run("should_return_error_when_staged_diff_command_fails_with_exit_minus_one", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --cached --name-only":
				return coreports.ShellResult{ExitCode: -1}, errors.New("cached validation failed")
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}}}
		if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "failed to validate staged destination diff") {
			t.Fatalf("expected staged diff failure, got %v", err)
		}
	})

	t.Run("should_return_error_when_destination_diff_command_fails_with_exit_minus_one", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --cached --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --name-only":
				return coreports.ShellResult{ExitCode: -1}, errors.New("diff validation failed")
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}}}
		if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "failed to validate destination diff") {
			t.Fatalf("expected destination diff failure, got %v", err)
		}
	})

	t.Run("should_return_error_when_destination_head_command_fails_with_exit_minus_one", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --cached --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git rev-parse HEAD":
				return coreports.ShellResult{ExitCode: -1}, errors.New("head validation failed")
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}}}
		if _, _, err := e.validateDestinationAfterResolution(ctx, workingDir, "", ""); err == nil || !strings.Contains(err.Error(), "failed to validate destination head") {
			t.Fatalf("expected destination head failure, got %v", err)
		}
	})

	t.Run("should_return_resolved_when_destination_status_changes_without_head_change", func(t *testing.T) {
		e := &Executor{svc: Services{Shell: &scriptedShellRunner{runFn: func(_ context.Context, req coreports.ShellRequest) (coreports.ShellResult, error) {
			switch req.Command {
			case "git rev-parse --verify MERGE_HEAD", "git rev-parse --verify REBASE_HEAD", "git rev-parse --verify CHERRY_PICK_HEAD", "git rev-parse --verify REVERT_HEAD":
				return coreports.ShellResult{ExitCode: 1}, nil
			case "git status --porcelain=v1":
				return coreports.ShellResult{Stdout: " M file.txt\n", ExitCode: 0}, nil
			case "git diff --cached --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git diff --name-only":
				return coreports.ShellResult{Stdout: "", ExitCode: 0}, nil
			case "git rev-parse HEAD":
				return coreports.ShellResult{Stdout: "same-head\n", ExitCode: 0}, nil
			default:
				return coreports.ShellResult{ExitCode: 0}, nil
			}
		}}}}
		resolved, commands, err := e.validateDestinationAfterResolution(ctx, workingDir, "", "same-head")
		if err != nil {
			t.Fatalf("expected resolution validation success, got %v", err)
		}
		if !resolved || len(commands) == 0 {
			t.Fatalf("expected resolved destination, got resolved=%v commands=%#v", resolved, commands)
		}
	})

	t.Run("should_keep_worktree_when_cleanup_is_disabled_for_waiting_approval", func(t *testing.T) {
		provider := &scriptedWorktreeProvider{cleanupFn: func(context.Context, coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error) {
			return coreports.CleanupResult{Removed: true}, nil
		}}
		executor := &Executor{svc: Services{Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
		meta := &corerun.WorktreeMetadata{}
		state := newWorktreeTestState(plan, workingDir, workingDir)
		state.plan.Workflow.Worktree.Cleanup.OnSuccess = ptrBool(true)

		executor.cleanupWorktree(ctx, state, meta, corerun.RunWaitingApproval)
		if meta.CleanupStatus != corerun.WorktreeCleanupKept {
			t.Fatalf("expected waiting approval to keep worktree, got %#v", meta)
		}
		if len(provider.cleanupReqs) != 0 {
			t.Fatalf("expected cleanup to be skipped, got %#v", provider.cleanupReqs)
		}
	})

	t.Run("should_skip_cleanup_when_worktree_provider_is_missing", func(t *testing.T) {
		executor := &Executor{svc: Services{Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{})}}
		meta := &corerun.WorktreeMetadata{}
		state := newWorktreeTestState(plan, workingDir, workingDir)
		state.plan.Workflow.Worktree.Cleanup.OnSuccess = ptrBool(true)

		executor.cleanupWorktree(ctx, state, meta, corerun.RunSuccess)
		if meta.CleanupStatus != "" {
			t.Fatalf("expected no cleanup status when provider is missing, got %#v", meta)
		}
	})

	t.Run("should_keep_worktree_when_cleanup_provider_reports_not_removed", func(t *testing.T) {
		provider := &scriptedWorktreeProvider{cleanupFn: func(context.Context, coreports.CleanupWorktreeRequest) (coreports.CleanupResult, error) {
			return coreports.CleanupResult{Removed: false}, nil
		}}
		executor := &Executor{svc: Services{Worktrees: coreports.NewStaticWorktreeProviderRegistry(map[string]coreports.WorktreeProvider{"git": provider})}}
		meta := &corerun.WorktreeMetadata{}
		state := newWorktreeTestState(plan, workingDir, workingDir)
		state.plan.Workflow.Worktree.Cleanup.OnSuccess = ptrBool(true)

		executor.cleanupWorktree(ctx, state, meta, corerun.RunSuccess)
		if meta.CleanupStatus != corerun.WorktreeCleanupKept {
			t.Fatalf("expected kept worktree, got %#v", meta)
		}
	})

	t.Run("should_sort_changed_files_by_path_and_preserve_old_path", func(t *testing.T) {
		got := toSortedChangedFiles([]coreports.FileChange{
			{Path: "z.txt", Status: "M", OldPath: "old-z.txt"},
			{Path: "a.txt", Status: "A", OldPath: "old-a.txt"},
		})
		want := []corerun.WorktreeChangedFile{
			{Path: "a.txt", Status: "A", OldPath: "old-a.txt"},
			{Path: "z.txt", Status: "M", OldPath: "old-z.txt"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("expected sorted changes, got %#v", got)
		}
	})

	// The JSON marshal error returns in saveWorktreeStatus, saveConflictsArtifact
	// and saveMergeLogArtifact are not forced here. Their inputs are concrete
	// serializable structs/maps, so those failure paths are unreachable without
	// unsafe mutation of production types.
}
