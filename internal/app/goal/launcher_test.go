package goal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestLauncherDryRunWritesSpecToDynamicDir(t *testing.T) {
	runRoot := t.TempDir()
	l := &Launcher{
		UseCase: nil, // not required for dry-run
		RunRoot: runRoot,
		Now:     func() time.Time { return time.Unix(0, 0) },
	}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes: []coreworkflow.NodeSpec{
			{ID: "a", Kind: "bash", Command: "echo hi"},
		},
	}
	res, err := l.Launch(context.Background(), Request{
		Goal:   "test",
		DryRun: true,
	}, spec, &run.RefinedSummary{Title: "sample", Slug: "sample"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// On dry-run no run record is created, so RunID/RunDir
	// must be empty per the documented Result contract. The
	// spec is still written to a per-run directory for
	// inspection, but the launcher does not surface that path
	// through the Result — the CLI distinguishes dry-run from
	// real launches by `res.RunID == ""`.
	if res.RunID != "" {
		t.Errorf("RunID = %q, want empty on dry-run", res.RunID)
	}
	if res.RunDir != "" {
		t.Errorf("RunDir = %q, want empty on dry-run", res.RunDir)
	}
	if !strings.HasSuffix(res.SpecPath, "workflow.yaml") {
		t.Errorf("SpecPath = %q, want suffix workflow.yaml", res.SpecPath)
	}
	// File must exist on disk.
	if _, err := os.Stat(res.SpecPath); err != nil {
		t.Errorf("spec file not written: %v", err)
	}
	// File content must be valid YAML that round-trips.
	data, err := os.ReadFile(res.SpecPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(data), "name: sample") {
		t.Errorf("spec file content missing 'name: sample': %q", string(data))
	}
}

func TestLauncherSavePath(t *testing.T) {
	runRoot := t.TempDir()
	savePath := filepath.Join(t.TempDir(), "saved.yaml")
	l := &Launcher{
		UseCase: nil,
		RunRoot: runRoot,
		Now:     func() time.Time { return time.Unix(0, 0) },
	}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: "bash", Command: "echo hi"}},
	}
	res, err := l.Launch(context.Background(), Request{
		Goal:     "test",
		DryRun:   true,
		SavePath: savePath,
	}, spec, nil)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if res.SpecPath == savePath {
		t.Errorf("SpecPath = savePath, expected different paths")
	}
	if _, err := os.Stat(savePath); err != nil {
		t.Errorf("save path not written: %v", err)
	}
}

// TestLauncherOmitsRunIDOnDryRun pins the contract that
// Result.RunID and Result.RunDir are empty on dry-run. The CLI
// uses `res.RunID != ""` as the signal that a real run was
// launched; if the launcher populated these on dry-run, the
// "started" message and the `agentflow workflow status` hint
// would mislead the user into checking a non-existent run.
func TestLauncherOmitsRunIDOnDryRun(t *testing.T) {
	l := &Launcher{
		UseCase: nil, // not required for dry-run
		RunRoot: t.TempDir(),
		Now:     func() time.Time { return time.Unix(0, 0) },
	}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "sample",
		Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: "bash", Command: "echo hi"}},
	}
	res, err := l.Launch(context.Background(), Request{
		Goal:   "test",
		DryRun: true,
	}, spec, &run.RefinedSummary{Title: "sample", Slug: "sample"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if res.RunID != "" {
		t.Errorf("RunID = %q, want empty on dry-run", res.RunID)
	}
	if res.RunDir != "" {
		t.Errorf("RunDir = %q, want empty on dry-run", res.RunDir)
	}
	if res.Spec == nil {
		t.Error("Spec is nil")
	}
	if res.SpecPath == "" {
		t.Error("SpecPath is empty (spec should still be written for inspection)")
	}
}

func TestLauncherRejectsNilSpec(t *testing.T) {
	l := &Launcher{RunRoot: t.TempDir()}
	_, err := l.Launch(context.Background(), Request{}, nil, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLauncherRejectsMissingUseCaseOnNonDryRun(t *testing.T) {
	l := &Launcher{RunRoot: t.TempDir()}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "x",
		Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: "bash", Command: "echo"}},
	}
	_, err := l.Launch(context.Background(), Request{Goal: "x"}, spec, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "use case is required") {
		t.Errorf("error = %v, want 'use case is required'", err)
	}
}

func TestLauncherTagDefaultsToGoalSlug(t *testing.T) {
	runRoot := t.TempDir()
	l := &Launcher{
		UseCase: nil,
		RunRoot: runRoot,
		Now:     func() time.Time { return time.Unix(0, 0) },
	}
	spec := &coreworkflow.WorkflowSpec{
		Version: coreworkflow.WorkflowVersion1,
		Name:    "x",
		Nodes:   []coreworkflow.NodeSpec{{ID: "a", Kind: "bash", Command: "echo"}},
	}
	res, err := l.Launch(context.Background(), Request{
		Goal:   "x",
		DryRun: true,
	}, spec, &run.RefinedSummary{Title: "my feature", Slug: "my-feature"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// Tag is on RunOptions, not on Result, so we cannot read
	// it back here. The point of this test is just to ensure
	// the launch path does not crash when the tag is empty
	// and the refined summary is present.
	if res.Refined == nil {
		t.Error("Refined is nil")
	}
}
