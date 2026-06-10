package handlers

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (e *Executor) saveWorktreeStatus(ctx context.Context, state *ExecutionState, meta corerun.WorktreeMetadata) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	masked := []byte(state.masker.MaskString(string(data)))
	art := corerun.Artifact{
		ID:           "worktree/status.json",
		Name:         "status.json",
		RelativePath: "worktree/status.json",
		MediaType:    "application/json",
		Kind:         corerun.ArtifactKindCustom,
	}
	return e.svc.Runs.SaveArtifact(ctx, state.runID, art, masked)
}

func (e *Executor) saveArtifact(ctx context.Context, state *ExecutionState, name string, mediaType string, data []byte) error {
	masked := []byte(state.masker.MaskString(string(data)))
	art := corerun.Artifact{
		ID:           name,
		Name:         filepath.Base(name),
		RelativePath: name,
		MediaType:    mediaType,
		Kind:         corerun.ArtifactKindCustom,
	}
	return e.svc.Runs.SaveArtifact(ctx, state.runID, art, masked)
}

func (e *Executor) saveConflictsArtifact(ctx context.Context, state *ExecutionState, meta corerun.WorktreeMetadata) error {
	body := map[string]any{
		"files":                           meta.Conflicts,
		"base_commit":                     meta.BaseCommit,
		"destination_commit_before_merge": meta.DestinationCommitBefore,
		"destination_commit_after_merge":  meta.DestinationCommitAfter,
		"destination":                     meta.Destination,
		"worktree_path":                   meta.WorktreePath,
		"changed_files":                   meta.ChangedFiles,
		"commands":                        meta.Commands,
	}
	data, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return err
	}
	return e.saveArtifact(ctx, state, "worktree/conflicts.json", "application/json", data)
}

func (e *Executor) saveMergeLogArtifact(ctx context.Context, state *ExecutionState, meta corerun.WorktreeMetadata) error {
	log := map[string]any{
		"merge_status":  meta.MergeStatus,
		"changed_files": meta.ChangedFiles,
		"commands":      meta.Commands,
	}
	data, err := json.MarshalIndent(log, "", "  ")
	if err != nil {
		return err
	}
	return e.saveArtifact(ctx, state, "worktree/merge.log", "application/json", data)
}

func toSortedChangedFiles(files []coreports.FileChange) []corerun.WorktreeChangedFile {
	out := make([]corerun.WorktreeChangedFile, len(files))
	for i, f := range files {
		out[i] = corerun.WorktreeChangedFile{
			Path:    f.Path,
			Status:  f.Status,
			OldPath: f.OldPath,
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out
}

func toWorktreeConflicts(conflicts []coreports.Conflict) []corerun.WorktreeConflict {
	out := make([]corerun.WorktreeConflict, len(conflicts))
	for i, c := range conflicts {
		out[i] = corerun.WorktreeConflict{Path: c.Path, Reason: c.Reason}
	}
	return out
}

func appendGitCommands(dst []corerun.WorktreeGitCommand, src []coreports.GitCommand) []corerun.WorktreeGitCommand {
	for _, c := range src {
		dst = append(dst, corerun.WorktreeGitCommand{
			Command:  c.Command,
			ExitCode: c.ExitCode,
			Stdout:   c.Stdout,
			Stderr:   c.Stderr,
		})
	}
	return dst
}
