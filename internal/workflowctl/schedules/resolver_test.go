package schedules

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

func TestIsWorkflowPathReturnsFalseForBareYamlFilename(t *testing.T) {
	// A bare filename without path separator or existing file is not a workflow path
	if paths.IsWorkflowPath("nonexistent-workflow.yaml") {
		t.Error("expected non-existent bare yaml filename to not be a workflow path")
	}
}

func TestIsWorkflowPathReturnsTrueForAbsolutePath(t *testing.T) {
	if !paths.IsWorkflowPath("/tmp/workflow.yaml") {
		t.Error("expected absolute path to be a workflow path")
	}
}

func TestIsWorkflowPathReturnsTrueForExistingFile(t *testing.T) {
	tmp := t.TempDir()
	f := filepath.Join(tmp, "wf.yaml")
	if err := os.WriteFile(f, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if !paths.IsWorkflowPath(f) {
		t.Error("expected existing file to be a workflow path")
	}
}

func TestIsWorkflowPathReturnsFalseForNameWithoutExtension(t *testing.T) {
	if paths.IsWorkflowPath("build") {
		t.Error("expected name without extension to not be a workflow path")
	}
}

func TestResolveWorkingDirReturnsEmptyForEmptyInput(t *testing.T) {
	got, err := ResolveWorkingDir("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "" {
		t.Errorf("ResolveWorkingDir(\"\") = %q, want empty", got)
	}
}

func TestResolveWorkingDirReturnsCleanAbsolutePath(t *testing.T) {
	got, err := ResolveWorkingDir("/tmp/../tmp/foo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Error("expected absolute path")
	}
	if strings.Contains(got, "..") {
		t.Error("expected path to be cleaned")
	}
}

func TestResolveWorkflowRefRequiresNonEmptyRef(t *testing.T) {
	_, err := ResolveWorkflowRef(context.Background(), "", "")
	if err == nil {
		t.Error("expected error for empty ref")
	}
}

func TestResolveWorkflowRefReturnsAbsPathForFilePath(t *testing.T) {
	tmp := t.TempDir()
	f := filepath.Join(tmp, "wf.yaml")
	if err := os.WriteFile(f, []byte("name: test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveWorkflowRef(context.Background(), f, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Error("expected absolute path")
	}
}
