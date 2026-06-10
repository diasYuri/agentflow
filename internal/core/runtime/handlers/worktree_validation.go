package handlers

import (
	"context"
	"fmt"
	"strings"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

var worktreeStateFiles = []string{"MERGE_HEAD", "REBASE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"}

func (e *Executor) currentGitHead(ctx context.Context, workingDir string) string {
	if e.svc.Shell == nil || workingDir == "" {
		return ""
	}
	res, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{
		Command:    "git rev-parse HEAD",
		WorkingDir: workingDir,
	})
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

func (e *Executor) validateDestinationAfterResolution(ctx context.Context, workingDir string, beforeStatus string, beforeHead string) (bool, []coreports.GitCommand, error) {
	if e.svc.Shell == nil || workingDir == "" {
		return false, nil, fmt.Errorf("shell runner unavailable for resolution validation")
	}
	var commands []coreports.GitCommand

	for _, stateFile := range worktreeStateFiles {
		cmd := "git rev-parse --verify " + stateFile
		res, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{Command: cmd, WorkingDir: workingDir})
		commands = append(commands, shellResultToWorktreeCommand(cmd, res))
		if err != nil && res.ExitCode == -1 {
			return false, commands, fmt.Errorf("failed to validate git state: %w", err)
		}
		if res.ExitCode == 0 {
			return false, commands, fmt.Errorf("destination has unresolved git state %s", stateFile)
		}
	}

	status, statusCommands, err := e.destinationPorcelainStatus(ctx, workingDir)
	commands = append(commands, statusCommands...)
	if err != nil {
		return false, commands, err
	}

	cachedCmd := "git diff --cached --name-only"
	cached, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{Command: cachedCmd, WorkingDir: workingDir})
	commands = append(commands, shellResultToWorktreeCommand(cachedCmd, cached))
	if err != nil || cached.ExitCode != 0 {
		if err != nil && cached.ExitCode == -1 {
			return false, commands, fmt.Errorf("failed to validate staged destination diff: %w", err)
		}
		return false, commands, fmt.Errorf("failed to validate staged destination diff: %s", cached.Stderr)
	}

	diffCmd := "git diff --name-only"
	diff, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{Command: diffCmd, WorkingDir: workingDir})
	commands = append(commands, shellResultToWorktreeCommand(diffCmd, diff))
	if err != nil || diff.ExitCode != 0 {
		if err != nil && diff.ExitCode == -1 {
			return false, commands, fmt.Errorf("failed to validate destination diff: %w", err)
		}
		return false, commands, fmt.Errorf("failed to validate destination diff: %s", diff.Stderr)
	}

	headCmd := "git rev-parse HEAD"
	head, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{Command: headCmd, WorkingDir: workingDir})
	commands = append(commands, shellResultToWorktreeCommand(headCmd, head))
	if err != nil || head.ExitCode != 0 {
		if err != nil && head.ExitCode == -1 {
			return false, commands, fmt.Errorf("failed to validate destination head: %w", err)
		}
		return false, commands, fmt.Errorf("failed to validate destination head: %s", head.Stderr)
	}

	if beforeHead != "" && strings.TrimSpace(head.Stdout) != "" && strings.TrimSpace(head.Stdout) != strings.TrimSpace(beforeHead) {
		return true, commands, nil
	}

	if strings.TrimSpace(status) != strings.TrimSpace(beforeStatus) ||
		strings.TrimSpace(cached.Stdout) != "" ||
		strings.TrimSpace(diff.Stdout) != "" {
		return true, commands, nil
	}

	return false, commands, nil
}

func (e *Executor) destinationPorcelainStatus(ctx context.Context, workingDir string) (string, []coreports.GitCommand, error) {
	if e.svc.Shell == nil || workingDir == "" {
		return "", nil, fmt.Errorf("shell runner unavailable for destination status")
	}
	statusCmd := "git status --porcelain=v1"
	status, err := e.svc.Shell.Run(ctx, coreports.ShellRequest{Command: statusCmd, WorkingDir: workingDir})
	commands := []coreports.GitCommand{shellResultToWorktreeCommand(statusCmd, status)}
	if err != nil || status.ExitCode != 0 {
		if err != nil && status.ExitCode == -1 {
			return "", commands, fmt.Errorf("failed to validate destination status: %w", err)
		}
		return "", commands, fmt.Errorf("failed to validate destination status: %s", status.Stderr)
	}
	return status.Stdout, commands, nil
}

func shellResultToWorktreeCommand(command string, result coreports.ShellResult) coreports.GitCommand {
	return coreports.GitCommand{
		Command:  command,
		ExitCode: result.ExitCode,
		Stdout:   result.Stdout,
		Stderr:   result.Stderr,
	}
}

func buildConflictResolutionPrompt(state *ExecutionState, meta corerun.WorktreeMetadata, changeSet coreports.ChangeSet) string {
	var b strings.Builder
	b.WriteString("Resolve worktree merge conflicts for workflow ")
	b.WriteString(state.plan.Workflow.Name)
	b.WriteString(".\n\nBase commit: ")
	b.WriteString(meta.BaseCommit)
	b.WriteString("\nDestination: ")
	b.WriteString(meta.Destination)
	b.WriteString("\nWorktree: ")
	b.WriteString(meta.WorktreePath)
	b.WriteString("\n\nChanged files:\n")
	for _, f := range meta.ChangedFiles {
		b.WriteString("- ")
		b.WriteString(f.Path)
		b.WriteString(" (")
		b.WriteString(f.Status)
		b.WriteString(")\n")
	}
	if len(meta.Conflicts) > 0 {
		b.WriteString("\nConflicts:\n")
		for _, c := range meta.Conflicts {
			b.WriteString("- ")
			b.WriteString(c.Path)
			b.WriteString(": ")
			b.WriteString(c.Reason)
			b.WriteString("\n")
		}
	}
	b.WriteString("\nApply the changes from the worktree to the destination and resolve any conflicts.")
	return b.String()
}
