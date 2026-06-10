package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/diasYuri/agentflow/internal/tui/theme"
	"github.com/spf13/cobra"
)

func TestHelperFunctionsCoverEdgeCases(t *testing.T) {
	t.Run("formatAge", func(t *testing.T) {
		if got := formatAge(time.Time{}); got != "-" {
			t.Fatalf("expected zero time to render -, got %q", got)
		}

		if got := formatAge(time.Now().Add(-3 * time.Second)); got != "3s" {
			t.Fatalf("expected rounded age, got %q", got)
		}

		if got := formatAge(time.Now().Add(2 * time.Second)); got != "0s" {
			t.Fatalf("expected future time to clamp to zero, got %q", got)
		}
	})

	t.Run("formatWorkflowElapsed", func(t *testing.T) {
		started := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
		finished := started.Add(5 * time.Minute)
		if got := formatWorkflowElapsed(daemon.WorkflowRun{}); got != "-" {
			t.Fatalf("expected empty run to render -, got %q", got)
		}
		if got := formatWorkflowElapsed(daemon.WorkflowRun{
			Status:     "success",
			StartedAt:  started,
			FinishedAt: finished,
		}); got != "5m0s" {
			t.Fatalf("expected terminal duration, got %q", got)
		}
		if got := formatWorkflowElapsed(daemon.WorkflowRun{
			Status:     "failed",
			StartedAt:  started,
			FinishedAt: started.Add(-time.Second),
		}); got != "0s" {
			t.Fatalf("expected negative terminal duration to clamp to zero, got %q", got)
		}
		if got := formatWorkflowElapsed(daemon.WorkflowRun{
			Status:    "running",
			StartedAt: time.Now().Add(-2 * time.Hour),
		}); !strings.HasSuffix(got, "h0m0s") && !strings.HasSuffix(got, "h0m1s") {
			t.Fatalf("expected running duration, got %q", got)
		}
	})

	t.Run("firstNonEmpty", func(t *testing.T) {
		if got := firstNonEmpty(" ", "\t", "fallback"); got != "fallback" {
			t.Fatalf("expected fallback, got %q", got)
		}
		if got := firstNonEmpty("  keep me", "fallback"); got != "  keep me" {
			t.Fatalf("expected original value to be preserved, got %q", got)
		}
		if got := firstNonEmpty(); got != "" {
			t.Fatalf("expected empty input to return empty string, got %q", got)
		}
	})

	t.Run("terminalWidth", func(t *testing.T) {
		if got := terminalWidth(bytes.NewBuffer(nil)); got != 0 {
			t.Fatalf("expected buffers to be treated as non-interactive, got %d", got)
		}

		file, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })

		t.Setenv("COLUMNS", "77")
		if got := terminalWidth(file); got != 77 {
			t.Fatalf("expected COLUMNS override to win, got %d", got)
		}

		t.Setenv("COLUMNS", "not-a-number")
		if got := terminalWidth(file); got != 120 {
			t.Fatalf("expected char-device fallback when COLUMNS is invalid, got %d", got)
		}
	})

	t.Run("fitWidths", func(t *testing.T) {
		if got := fitWidths(nil, 80, 2, nil); len(got) != 0 {
			t.Fatalf("expected empty widths to remain empty, got %#v", got)
		}

		if got := fitWidths([]int{2, 3}, 10, 1, nil); got[0] != 2 || got[1] != 7 {
			t.Fatalf("expected extra space to expand the last column, got %#v", got)
		}

		if got := fitWidths([]int{10, 10}, 15, 1, []int{6, 6}); got[0] != 7 || got[1] != 7 {
			t.Fatalf("expected widths to shrink toward minimums, got %#v", got)
		}

		if got := fitWidths([]int{3, 3}, 1, 1, nil); got[0] != 1 || got[1] != 1 {
			t.Fatalf("expected widths to floor at one column, got %#v", got)
		}

		if got := fitWidths([]int{0, 2}, 5, 1, []int{1}); got[0] != 1 || got[1] != 3 {
			t.Fatalf("expected mismatched minimum widths to be ignored, got %#v", got)
		}

		if got := fitWidths([]int{1, 1}, 1, 1, []int{1, 1}); got[0] != 1 || got[1] != 1 {
			t.Fatalf("expected fully clamped widths to remain unchanged, got %#v", got)
		}
	})

	t.Run("padOrTruncate", func(t *testing.T) {
		if got := padOrTruncate("abcdef", 0); got != "abcdef" {
			t.Fatalf("expected zero width to return original value, got %q", got)
		}
		if got := padOrTruncate("abcdef", 1); got != "a" {
			t.Fatalf("expected width 1 to cut exactly one byte, got %q", got)
		}
		if got := padOrTruncate("abcdef", 3); got != "ab…" {
			t.Fatalf("expected ellipsis truncation, got %q", got)
		}
		if got := padOrTruncate("abc", 8); got != "abc" {
			t.Fatalf("expected short values to pass through unchanged, got %q", got)
		}
	})
}

func TestThemeValueAndExecuteCoverBranches(t *testing.T) {
	mode := theme.ModeDark
	v := &themeValue{mode: &mode}

	if got := v.String(); got != "dark" {
		t.Fatalf("expected string form dark, got %q", got)
	}
	if err := v.Set("light"); err != nil {
		t.Fatalf("unexpected set error: %v", err)
	}
	if mode != theme.ModeLight {
		t.Fatalf("expected set to update mode, got %s", mode)
	}
	if err := v.Set("invalid"); err == nil || !strings.Contains(err.Error(), "invalid theme") {
		t.Fatalf("expected invalid theme error, got %v", err)
	}
	if got := v.Type(); got != "string" {
		t.Fatalf("expected type string, got %q", got)
	}

	oldArgs := os.Args
	os.Args = []string{"agentflow", "--help"}
	t.Cleanup(func() { os.Args = oldArgs })

	if err := Execute(context.Background()); err != nil {
		t.Fatalf("unexpected execute error: %v", err)
	}
}

func TestResolveDaemonWorkflowRefCoversPathAndRepositoryBranches(t *testing.T) {
	t.Run("path", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "workflow.yaml")
		if err := os.WriteFile(path, []byte("version: \"1\"\nname: demo\nnodes: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := resolveDaemonWorkflowRef(context.Background(), path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != filepath.Clean(path) {
			t.Fatalf("expected cleaned absolute path, got %q", got)
		}
	})

	t.Run("repository", func(t *testing.T) {
		setupDaemonRunWorkflow(t)

		got, err := resolveDaemonWorkflowRef(context.Background(), "daemon-run")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got == "" || !filepath.IsAbs(got) {
			t.Fatalf("expected repository lookup to return absolute path, got %q", got)
		}
	})

	// filepath.Abs only fails if the current working directory cannot be
	// resolved. That is not practical to force here without destabilizing the
	// test process, so the error branch remains intentionally unexercised.
}

func TestResolveWorkflowRunContextCoversProjectAndWorkingDirBranches(t *testing.T) {
	dir := t.TempDir()
	projectRoot := filepath.Join(dir, "project")
	workflowDir := filepath.Join(projectRoot, ".agentflow", "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	workflowPath := filepath.Join(workflowDir, "demo.yaml")
	if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeProjectsFile(t, filepath.Join(dir, "home", ".agentflow", "projects.json"), []map[string]string{
		{"name": "demo", "path": projectRoot},
	})
	t.Setenv("HOME", filepath.Join(dir, "home"))

	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldwd) })

	cmd := &cobra.Command{}
	cmd.Flags().String("working-dir", ".", "")

	ref, workingDir, err := resolveWorkflowRunContext(cmd, "demo", &options{project: "demo", workingDir: "."})
	if err != nil {
		t.Fatalf("unexpected project resolution error: %v", err)
	}
	if ref != workflowPath {
		t.Fatalf("expected workflow path %q, got %q", workflowPath, ref)
	}
	if workingDir != filepath.Clean(projectRoot) {
		t.Fatalf("expected project working dir %q, got %q", filepath.Clean(projectRoot), workingDir)
	}

	cmd = &cobra.Command{}
	cmd.Flags().String("working-dir", ".", "")
	if err := cmd.Flags().Set("working-dir", filepath.Join(dir, "explicit")); err != nil {
		t.Fatal(err)
	}
	_, workingDir, err = resolveWorkflowRunContext(cmd, "demo", &options{project: "demo", workingDir: filepath.Join(dir, "explicit")})
	if err != nil {
		t.Fatalf("unexpected explicit working-dir error: %v", err)
	}
	if workingDir != filepath.Clean(filepath.Join(dir, "explicit")) {
		t.Fatalf("expected explicit working dir to win, got %q", workingDir)
	}

	cmd = &cobra.Command{}
	cmd.Flags().String("working-dir", ".", "")
	if _, _, err := resolveWorkflowRunContext(cmd, "demo", &options{project: "missing", workingDir: "."}); err == nil {
		t.Fatal("expected missing project to fail")
	}
}

func TestDaemonProviderEnvReturnsBaseEnvWhenPathsAreEmpty(t *testing.T) {
	env, err := daemonProviderEnv([]string{"PATH=/usr/bin"}, &options{})
	if err != nil {
		t.Fatalf("unexpected env error: %v", err)
	}
	if len(env) != 1 || env[0] != "PATH=/usr/bin" {
		t.Fatalf("expected base environment to pass through unchanged, got %#v", env)
	}
}
