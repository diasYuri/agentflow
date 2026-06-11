package local

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/run"
)

// TestRepository_SourceGoalRoutesToDynamicSubdir verifies that
// goal-sourced runs are persisted under <baseDir>/dynamic/<id>/
// while workflow-sourced runs continue to use <baseDir>/<id>/.
func TestRepository_SourceGoalRoutesToDynamicSubdir(t *testing.T) {
	tmp := t.TempDir()
	r := New(tmp)
	ctx := context.Background()

	// Workflow run: under baseDir directly.
	if _, err := r.CreateRun(ctx, run.RunMetadata{
		RunID:    "wf-1",
		Workflow: "wf",
		Source:   run.SourceWorkflow,
	}); err != nil {
		t.Fatalf("create wf run: %v", err)
	}
	wfDir := filepath.Join(tmp, "wf-1")
	if _, err := os.Stat(wfDir); err != nil {
		t.Fatalf("wf-1 dir not at %s: %v", wfDir, err)
	}

	// Goal run: under baseDir/dynamic/.
	if _, err := r.CreateRun(ctx, run.RunMetadata{
		RunID:    "goal-1",
		Workflow: "generated",
		Source:   run.SourceGoal,
	}); err != nil {
		t.Fatalf("create goal run: %v", err)
	}
	goalDir := filepath.Join(tmp, "dynamic", "goal-1")
	if _, err := os.Stat(goalDir); err != nil {
		t.Fatalf("goal-1 dir not at %s: %v", goalDir, err)
	}

	// RunDir should find both, regardless of source.
	if d, ok := r.RunDir("wf-1"); !ok || d != wfDir {
		t.Errorf("RunDir(wf-1) = %q, %v; want %q, true", d, ok, wfDir)
	}
	if d, ok := r.RunDir("goal-1"); !ok || d != goalDir {
		t.Errorf("RunDir(goal-1) = %q, %v; want %q, true", d, ok, goalDir)
	}
}

func TestRepository_NormalizesUnknownSource(t *testing.T) {
	tmp := t.TempDir()
	r := New(tmp)
	ctx := context.Background()

	// Garbage source should normalize to SourceWorkflow.
	if _, err := r.CreateRun(ctx, run.RunMetadata{
		RunID:    "wf-1",
		Workflow: "wf",
		Source:   run.RunSource("garbage"),
	}); err != nil {
		t.Fatalf("create run: %v", err)
	}
	wfDir := filepath.Join(tmp, "wf-1")
	if _, err := os.Stat(wfDir); err != nil {
		t.Fatalf("garbage source did not normalize to workflow dir: %v", err)
	}
}

func TestRepository_GoalRunPersistsSource(t *testing.T) {
	tmp := t.TempDir()
	r := New(tmp)
	ctx := context.Background()

	if _, err := r.CreateRun(ctx, run.RunMetadata{
		RunID:        "goal-1",
		Workflow:     "generated",
		Source:       run.SourceGoal,
		GoalText:     "fix the auth bug",
		RefinedGoal:  &run.RefinedSummary{Title: "fix-auth", Slug: "fix-auth", Scope: "x"},
	}); err != nil {
		t.Fatalf("create goal run: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(tmp, "dynamic", "goal-1", "run.json"))
	if err != nil {
		t.Fatalf("read run.json: %v", err)
	}
	s := string(data)
	if !strings.Contains(s, `"source": "goal"`) {
		t.Errorf("run.json missing source=goal: %s", s)
	}
	if !strings.Contains(s, `"goal_text": "fix the auth bug"`) {
		t.Errorf("run.json missing goal_text: %s", s)
	}
	if !strings.Contains(s, `"title": "fix-auth"`) {
		t.Errorf("run.json missing refined title: %s", s)
	}
}

func TestRepository_RunDirFindsLegacyRuns(t *testing.T) {
	tmp := t.TempDir()
	r := New(tmp)
	// Pre-create a legacy run dir at the base (simulating a
	// run that existed before the dynamic-runs refactor).
	legacy := filepath.Join(tmp, "old-run")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatalf("create legacy: %v", err)
	}
	if d, ok := r.RunDir("old-run"); !ok || d != legacy {
		t.Errorf("RunDir(old-run) = %q, %v; want %q, true", d, ok, legacy)
	}
}

// Use time to silence unused import warnings on toolchains
// that strip unused imports differently. The repository
// doesn't expose Now, but the import keeps the build green in
// the rare case where the file is otherwise empty.
var _ = time.Now
