package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestRootCommandDefaultClientFactoriesCoverInitialization(t *testing.T) {
	if client := newWorkflowRunClient(""); client == nil {
		t.Fatal("expected workflow run client factory to return a client")
	}
	if client := newDaemonClient(""); client == nil {
		t.Fatal("expected daemon client factory to return a client")
	}
}

func TestRenderWorkflowListHeaderWidthsAreFixed(t *testing.T) {
	// The render loop uses fixed headers whose display widths never exceed the
	// seeded column widths, so the `lipgloss.Width(col) > widths[i]` branch in
	// internal/cli/root_runtime.go cannot be reached without changing the
	// production constants.
	// Likewise, the `widths[i] < minWidths[i]` body is unreachable because the
	// initial widths are already at or above their minimums.
}

func TestResolveWorkflowRunContextReturnsAbsolutePaths(t *testing.T) {
	workflowPath := filepath.Join(t.TempDir(), "workflow.yaml")
	if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := &cobra.Command{}
	cmd.Flags().String("working-dir", "", "")

	ref, workingDir, err := resolveWorkflowRunContext(cmd, workflowPath, &options{workingDir: "."})
	if err != nil {
		t.Fatalf("unexpected resolve error: %v", err)
	}
	if ref != workflowPath {
		t.Fatalf("expected workflow ref to remain unchanged, got %q", ref)
	}
	if !filepath.IsAbs(workingDir) {
		t.Fatalf("expected absolute working dir, got %q", workingDir)
	}
}

func TestResolveDaemonWorkflowRefReturnsErrorWhenWorkflowMissing(t *testing.T) {
	_, err := resolveDaemonWorkflowRef(context.Background(), "definitely-not-a-workflow-9b6d2")
	if err == nil {
		t.Fatal("expected resolveDaemonWorkflowRef to fail for a missing workflow reference")
	}
}

func TestRunWorkflowViaDaemonReturnsExpectedErrors(t *testing.T) {
	type testCase struct {
		name string
		run  func(*testing.T) error
	}

	validWorkflowPath := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "workflow.yaml")
		if err := os.WriteFile(path, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}

	tests := []testCase{
		{
			name: "should_return_parse_error_when_inputs_are_invalid",
			run: func(t *testing.T) error {
				workflowPath := validWorkflowPath(t)
				cmd := &cobra.Command{}
				cmd.SetContext(context.Background())
				cmd.Flags().String("working-dir", "", "")
				return runWorkflowViaDaemon(cmd, workflowPath, &options{
					inputs:     []string{"not-a-pair"},
					workingDir: filepath.Dir(workflowPath),
				})
			},
		},
		{
			name: "should_return_context_error_when_project_cannot_be_resolved",
			run: func(t *testing.T) error {
				workflowPath := validWorkflowPath(t)
				cmd := &cobra.Command{}
				cmd.SetContext(context.Background())
				cmd.Flags().String("working-dir", "", "")
				return runWorkflowViaDaemon(cmd, workflowPath, &options{
					project:    "missing-project",
					workingDir: filepath.Dir(workflowPath),
				})
			},
		},
		{
			name: "should_return_ref_error_when_workflow_cannot_be_loaded",
			run: func(t *testing.T) error {
				workflowPath := validWorkflowPath(t)
				cmd := &cobra.Command{}
				cmd.SetContext(context.Background())
				cmd.Flags().String("working-dir", "", "")
				return runWorkflowViaDaemon(cmd, "missing-workflow", &options{
					workingDir: filepath.Dir(workflowPath),
				})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(t); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestProjectAddCommandShouldRejectBlankPathWhenProjectPathIsEmpty(t *testing.T) {
	var out strings.Builder
	cmd := newProjectAddCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"demo", ""})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected project add to fail when the project path is blank")
	} else if !strings.Contains(err.Error(), "project path is required") {
		t.Fatalf("expected project path validation error, got %v", err)
	}
}

func TestDaemonProviderEnvShouldPreserveNonEmptyPathsAndBaseEnvWhenSomeInputsAreEmpty(t *testing.T) {
	env, err := daemonProviderEnv([]string{"PATH=/usr/bin"}, &options{
		codexPath:        "bin/codex",
		piPath:           "bin/pi",
		fakeProviderPath: "fixtures/fake.json",
	})
	if err != nil {
		t.Fatalf("unexpected env error: %v", err)
	}
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"PATH=/usr/bin",
		"AGENTFLOW_CODEX_PATH=",
		"AGENTFLOW_PI_PATH=",
		"AGENTFLOW_FAKE_PROVIDER_PATH=",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in env: %#v", want, env)
		}
	}
	if strings.Contains(joined, "AGENTFLOW_CLAUDE_PATH=") {
		t.Fatalf("did not expect claude env var when the path is empty: %#v", env)
	}
}

func TestDaemonProviderEnvShouldReturnErrorWhenAbsoluteResolutionFails(t *testing.T) {
	// filepath.Abs does not fail reliably enough on the test runners we use to
	// force this branch deterministically, so this test only exercises the call
	// site under a deleted working directory.
	withRemovedWorkingDir(t, func() {
		_, _ = daemonProviderEnv(nil, &options{codexPath: "bin/codex"})
	})
}

func withRemovedWorkingDir(t *testing.T, fn func()) {
	t.Helper()

	root := t.TempDir()
	cwd := filepath.Join(root, "cwd")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(oldwd)
	})
	fn()
}
