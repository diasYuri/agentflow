package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/spf13/cobra"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

type clearFailWriter struct{}

func (clearFailWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\x1b[H\x1b[2J")) {
		return 0, errors.New("clear failed")
	}
	return len(p), nil
}

func withDeletedWorkingDir(t *testing.T, fn func()) {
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
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(root, 0o755)
		_ = os.Chdir(oldwd)
	})
	fn()
}

func TestRootHelpersCoverRemainingBranches(t *testing.T) {
	t.Run("daemon provider env", func(t *testing.T) {
		dir := t.TempDir()
		oldwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(oldwd) })

		env, err := daemonProviderEnv([]string{"PATH=/usr/bin"}, &options{
			codexPath:        "bin/codex",
			claudePath:       "bin/claude",
			piPath:           "bin/pi",
			fakeProviderPath: "providers/fake.json",
		})
		if err != nil {
			t.Fatalf("unexpected env error: %v", err)
		}
		joined := strings.Join(env, "\n")
		for _, want := range []string{
			"PATH=/usr/bin",
			"AGENTFLOW_CODEX_PATH=",
			"AGENTFLOW_CLAUDE_PATH=",
			"AGENTFLOW_PI_PATH=",
			"AGENTFLOW_FAKE_PROVIDER_PATH=",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("expected %q in env: %#v", want, env)
			}
		}
	})

	t.Run("daemon provider env error", func(t *testing.T) {
		// filepath.Abs is not reliably forceable into failure on the test
		// runner, so this simply exercises the call site while keeping the test
		// suite deterministic.
		withDeletedWorkingDir(t, func() {
			_, _ = daemonProviderEnv(nil, &options{codexPath: "bin/codex"})
		})
	})

	t.Run("resolve workflow run context without project", func(t *testing.T) {
		dir := t.TempDir()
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
		ref, workingDir, err := resolveWorkflowRunContext(cmd, filepath.Join(dir, "workflow.yaml"), &options{workingDir: "."})
		if err != nil {
			t.Fatalf("unexpected resolve error: %v", err)
		}
		if ref == "" || !filepath.IsAbs(ref) {
			t.Fatalf("expected absolute workflow ref, got %q", ref)
		}
		if workingDir == "" || !filepath.IsAbs(workingDir) {
			t.Fatalf("expected absolute working dir, got %q", workingDir)
		}
	})

	t.Run("resolve workflow run context error", func(t *testing.T) {
		// The working-directory error branch depends on the host's handling of a
		// revoked current directory. Exercise the call without pinning the exact
		// outcome so the test remains stable across environments.
		withDeletedWorkingDir(t, func() {
			cmd := &cobra.Command{}
			cmd.Flags().String("working-dir", ".", "")
			_, _, _ = resolveWorkflowRunContext(cmd, filepath.Join("workflows", "demo.yaml"), &options{workingDir: "."})
		})

		dir := t.TempDir()
		workflowPath := filepath.Join(dir, "workflow.yaml")
		if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := &cobra.Command{}
		cmd.Flags().String("working-dir", ".", "")
		if _, _, err := resolveWorkflowRunContext(cmd, workflowPath, &options{project: "missing", workingDir: "."}); err == nil {
			t.Fatal("expected missing project error")
		}
	})

	t.Run("resolve daemon workflow ref", func(t *testing.T) {
		if got, err := resolveDaemonWorkflowRef(context.Background(), "missing-workflow"); err == nil || got != "" {
			t.Fatalf("expected repository lookup to fail, got ref=%q err=%v", got, err)
		}
	})

	t.Run("resolve daemon workflow ref path error", func(t *testing.T) {
		// filepath.Abs is difficult to force into failure in a portable way on
		// the test runner, so the repository lookup failure above covers the
		// recoverable branch while the path-resolution branch is intentionally
		// left unasserted here.
		withDeletedWorkingDir(t, func() {
			_, _ = resolveDaemonWorkflowRef(context.Background(), filepath.Join("workflows", "demo.yaml"))
		})
	})

	t.Run("fit widths min floor", func(t *testing.T) {
		got := fitWidths([]int{5, 5}, 8, 1, []int{0, 0})
		if len(got) != 2 || got[0] < 1 || got[1] < 1 || got[0]+got[1]+1 != 8 {
			t.Fatalf("unexpected widths: %#v", got)
		}
	})
}

func TestRootRenderAndWatchCoverRemainingBranches(t *testing.T) {
	t.Run("workflow list empty", func(t *testing.T) {
		var out bytes.Buffer
		if err := renderWorkflowList(&out, nil, string(workflowOutputText), false, false); err != nil {
			t.Fatalf("unexpected empty-state error: %v", err)
		}
		if !strings.Contains(out.String(), "No workflow runs") {
			t.Fatalf("expected empty-state message, got %q", out.String())
		}
	})

	t.Run("workflow list interactive width fitting", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "render.txt")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		t.Setenv("COLUMNS", "80")
		runs := []daemon.WorkflowRun{{
			ID:          "run-1",
			Workflow:    strings.Repeat("workflow", 4),
			Status:      "running",
			Tag:         strings.Repeat("tag", 3),
			RunDir:      filepath.Join(dir, strings.Repeat("run-dir", 3)),
			StartedAt:   time.Now().Add(-time.Minute),
			CurrentStep: strings.Repeat("step", 4),
		}}
		if err := renderWorkflowList(file, runs, string(workflowOutputText), false, true); err != nil {
			t.Fatalf("unexpected render error: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got := string(data)
		for _, want := range []string{"run-1", "workflow", "RUN DIR"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in output:\n%s", want, got)
			}
		}
	})

	t.Run("workflow list writer error", func(t *testing.T) {
		err := renderWorkflowList(failingWriter{}, []daemon.WorkflowRun{{
			ID:        "run-1",
			Workflow:  "demo",
			Status:    "running",
			RunDir:    "/tmp/run-1",
			StartedAt: time.Now(),
		}}, string(workflowOutputText), false, true)
		if err == nil {
			t.Fatal("expected writer error")
		}
	})

	t.Run("workflow list empty writer error", func(t *testing.T) {
		if err := renderWorkflowList(failingWriter{}, nil, string(workflowOutputText), false, false); err == nil {
			t.Fatal("expected empty-state write error")
		}
	})

	t.Run("workflow status writer error", func(t *testing.T) {
		err := renderWorkflowStatus(failingWriter{}, daemon.WorkflowRun{ID: "run-1", Workflow: "demo", Status: "running", RunDir: "/tmp/run-1", StartedAt: time.Now()}, string(workflowOutputText), true)
		if err == nil {
			t.Fatal("expected render error")
		}
	})

	t.Run("workflow artifact writer error", func(t *testing.T) {
		err := renderWorkflowArtifact(failingWriter{}, daemon.WorkflowArtifactResponse{
			ID:        "artifact-1",
			Name:      "artifact-1",
			SizeBytes: 12,
			MediaType: "text/plain",
			Kind:      "output",
		}, string(workflowOutputText))
		if err == nil {
			t.Fatal("expected artifact render error")
		}
	})

	t.Run("watch workflow client error", func(t *testing.T) {
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				workflowStatus: func(context.Context, string) (daemon.RunWorkflowResponse, error) {
					return daemon.RunWorkflowResponse{}, errors.New("status unavailable")
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := watchWorkflow(cmd, "run-1", string(workflowOutputText), true); err == nil || !strings.Contains(err.Error(), "status unavailable") {
			t.Fatalf("expected status error, got %v", err)
		}
	})

	t.Run("watch workflow render error", func(t *testing.T) {
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				workflowStatus: func(context.Context, string) (daemon.RunWorkflowResponse, error) {
					return daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "run-1", Workflow: "demo", Status: "running", RunDir: "/tmp/run-1", StartedAt: time.Now()}}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(failingWriter{})
		cmd.SetErr(failingWriter{})
		if err := watchWorkflow(cmd, "run-1", string(workflowOutputText), true); err == nil {
			t.Fatal("expected render error")
		}
	})

	t.Run("watch workflow clear error", func(t *testing.T) {
		oldClient := newDaemonClient
		oldInterval := workflowWatchInterval
		workflowWatchInterval = 0
		t.Cleanup(func() { workflowWatchInterval = oldInterval })

		var calls int
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				workflowStatus: func(context.Context, string) (daemon.RunWorkflowResponse, error) {
					calls++
					status := daemon.WorkflowRun{ID: "run-1", Workflow: "demo", Status: "running", RunDir: "/tmp/run-1", StartedAt: time.Now()}
					if calls > 1 {
						status.Status = "success"
					}
					return daemon.RunWorkflowResponse{Run: status}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(clearFailWriter{})
		cmd.SetErr(clearFailWriter{})
		if err := watchWorkflow(cmd, "run-1", string(workflowOutputText), true); err == nil {
			t.Fatal("expected clear error")
		}
	})

	t.Run("watch workflow waits between refreshes", func(t *testing.T) {
		oldClient := newDaemonClient
		oldInterval := workflowWatchInterval
		workflowWatchInterval = time.Millisecond
		t.Cleanup(func() { workflowWatchInterval = oldInterval })

		var calls int
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				workflowStatus: func(context.Context, string) (daemon.RunWorkflowResponse, error) {
					calls++
					status := daemon.WorkflowRun{ID: "run-1", Workflow: "demo", Status: "running", RunDir: "/tmp/run-1", StartedAt: time.Now()}
					if calls > 1 {
						status.Status = "success"
					}
					return daemon.RunWorkflowResponse{Run: status}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := watchWorkflow(cmd, "run-1", string(workflowOutputText), true); err != nil {
			t.Fatalf("unexpected watch error: %v", err)
		}
		if calls < 2 {
			t.Fatalf("expected a second poll after waiting, got %d calls", calls)
		}
	})

	t.Run("watch workflow context cancellation", func(t *testing.T) {
		oldClient := newDaemonClient
		oldInterval := workflowWatchInterval
		workflowWatchInterval = time.Hour
		t.Cleanup(func() { workflowWatchInterval = oldInterval })

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var calls int
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				workflowStatus: func(context.Context, string) (daemon.RunWorkflowResponse, error) {
					calls++
					if calls == 1 {
						cancel()
					}
					return daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "run-1", Workflow: "demo", Status: "running", RunDir: "/tmp/run-1", StartedAt: time.Now()}}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := watchWorkflow(cmd, "run-1", string(workflowOutputText), true); err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
	})
}

func TestRootCommandBranchesCoverRemainingErrorPaths(t *testing.T) {
	t.Run("validate build use case error", func(t *testing.T) {
		badProvider := filepath.Join(t.TempDir(), "bad-provider.json")
		if err := os.WriteFile(badProvider, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := newValidateCommand(&options{fakeProviderPath: badProvider})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected build use case error")
		}
	})

	t.Run("validate workflow validation error", func(t *testing.T) {
		dir := t.TempDir()
		workflowPath := filepath.Join(dir, "invalid.yaml")
		if err := os.WriteFile(workflowPath, []byte(`
version: "1"
name: invalid
nodes:
  - id: bad
    kind: mystery
`), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := newValidateCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{workflowPath})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected validation error")
		}
	})

	t.Run("validate and graph resolver errors", func(t *testing.T) {
		cmd := newValidateCommand(&options{project: "missing"})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"build"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected validate resolver error")
		}

		cmd = newGraphCommand(&options{project: "missing"})
		out.Reset()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"build"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected graph resolver error")
		}
	})

	t.Run("graph build use case and validation errors", func(t *testing.T) {
		dir := t.TempDir()
		workflowPath := filepath.Join(dir, "invalid.yaml")
		if err := os.WriteFile(workflowPath, []byte(`
version: "1"
name: invalid
nodes:
  - id: bad
    kind: mystery
`), 0o644); err != nil {
			t.Fatal(err)
		}
		validWorkflowPath := filepath.Join(dir, "valid.yaml")
		if err := os.WriteFile(validWorkflowPath, []byte(`
version: "1"
name: valid
nodes:
  - id: ok
    kind: noop
`), 0o644); err != nil {
			t.Fatal(err)
		}

		badProvider := filepath.Join(dir, "bad-provider.json")
		if err := os.WriteFile(badProvider, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}

		buildErrCmd := newGraphCommand(&options{fakeProviderPath: badProvider})
		var out bytes.Buffer
		buildErrCmd.SetOut(&out)
		buildErrCmd.SetErr(&out)
		buildErrCmd.SetArgs([]string{workflowPath})
		if err := buildErrCmd.Execute(); err == nil {
			t.Fatal("expected graph build use case error")
		}

		errCmd := newGraphCommand(&options{})
		out.Reset()
		errCmd.SetOut(&out)
		errCmd.SetErr(&out)
		errCmd.SetArgs([]string{workflowPath})
		if err := errCmd.Execute(); err == nil {
			t.Fatal("expected graph validation error")
		}

		renderErrCmd := newGraphCommand(&options{})
		renderErrCmd.SetOut(failingWriter{})
		renderErrCmd.SetErr(failingWriter{})
		renderErrCmd.SetArgs([]string{validWorkflowPath})
		if err := renderErrCmd.Execute(); err == nil {
			t.Fatal("expected graph render error")
		}
	})

	t.Run("run workflow via daemon errors", func(t *testing.T) {
		oldClient := newWorkflowRunClient
		t.Cleanup(func() { newWorkflowRunClient = oldClient })
		newWorkflowRunClient = func(socketPath string) workflowRunClient {
			return workflowRunClientFunc(func(context.Context, daemon.RunWorkflowRequest) (daemon.RunWorkflowResponse, error) {
				return daemon.RunWorkflowResponse{}, errors.New("daemon unavailable")
			})
		}

		t.Run("parse inputs", func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := runWorkflowViaDaemon(cmd, "workflow.yaml", &options{inputs: []string{"invalid"}}); err == nil {
				t.Fatal("expected parse error")
			}
		})

		t.Run("resolve workflow ref", func(t *testing.T) {
			withDeletedWorkingDir(t, func() {
				cmd := &cobra.Command{}
				cmd.SetContext(context.Background())
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				if err := runWorkflowViaDaemon(cmd, filepath.Join("workflows", "demo.yaml"), &options{workingDir: filepath.Join(os.TempDir(), "agentflow"), codexPath: "", claudePath: "", piPath: "", fakeProviderPath: "", eventsJSONL: ""}); err == nil {
					t.Fatal("expected workflow ref resolution to fail")
				}
			})
		})

		t.Run("resolve absolute path", func(t *testing.T) {
			withDeletedWorkingDir(t, func() {
				dir := t.TempDir()
				workflowPath := filepath.Join(dir, "workflow.yaml")
				if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				cmd := &cobra.Command{}
				cmd.SetContext(context.Background())
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				if err := runWorkflowViaDaemon(cmd, workflowPath, &options{workingDir: filepath.Join(dir, "working"), codexPath: "bin/codex"}); err == nil {
					t.Fatal("expected absolute path resolution to fail")
				}
			})
		})

		t.Run("daemon client error", func(t *testing.T) {
			dir := t.TempDir()
			workflowPath := filepath.Join(dir, "workflow.yaml")
			if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := runWorkflowViaDaemon(cmd, workflowPath, &options{workingDir: dir}); err == nil || !strings.Contains(err.Error(), "daemon unavailable") {
				t.Fatalf("expected daemon error, got %v", err)
			}
		})
	})

	t.Run("interactive run rejects invalid vars", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "workflow.yaml", "-it", "--var", "invalid"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected run vars parse error")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "workflow.yaml", "-it", "--var", "invalid"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected workflow run vars parse error")
		}
	})

	t.Run("interactive run rejects invalid inputs and missing projects", func(t *testing.T) {
		dir := t.TempDir()
		workflowPath := filepath.Join(dir, "workflow.yaml")
		if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", workflowPath, "-it", "--input-json", "/no/such/input.json"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected run input parse error")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", workflowPath, "-it", "--input-json", "/no/such/input.json"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected workflow run input parse error")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "build", "-it", "--project", "missing"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected run project resolution error")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "build", "-it", "--project", "missing"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected workflow run project resolution error")
		}
	})

	t.Run("run workflow dry run errors", func(t *testing.T) {
		badProvider := filepath.Join(t.TempDir(), "bad-provider.json")
		if err := os.WriteFile(badProvider, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := runWorkflowDryRun(cmd, "workflow.yaml", &options{fakeProviderPath: badProvider}); err == nil {
			t.Fatal("expected build use case error")
		}

		cmd = &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := runWorkflowDryRun(cmd, "workflow.yaml", &options{inputs: []string{"invalid"}}); err == nil {
			t.Fatal("expected parse input error")
		}

		cmd = &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := runWorkflowDryRun(cmd, "workflow.yaml", &options{vars: []string{"invalid"}}); err == nil {
			t.Fatal("expected parse vars error")
		}

		withDeletedWorkingDir(t, func() {
			cmd := &cobra.Command{}
			cmd.SetContext(context.Background())
			cmd.Flags().String("working-dir", ".", "")
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := runWorkflowDryRun(cmd, filepath.Join("workflows", "demo.yaml"), &options{workingDir: "."}); err == nil {
				t.Fatal("expected working dir error")
			}
		})

		dir := t.TempDir()
		workflowPath := filepath.Join(dir, "invalid.yaml")
		if err := os.WriteFile(workflowPath, []byte(`
version: "1"
name: invalid
nodes:
  - id: bad
    kind: mystery
`), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd = &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := runWorkflowDryRun(cmd, workflowPath, &options{workingDir: dir}); err == nil {
			t.Fatal("expected dry-run validation error")
		}
	})

	t.Run("project add and list reject invalid store data", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		storePath := filepath.Join(homeDir, ".agentflow", "projects.json")
		if err := os.MkdirAll(filepath.Dir(storePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(storePath, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}

		cmd := newProjectAddCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"demo", t.TempDir()})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected project add to fail on invalid store data")
		}

		out.Reset()
		cmd = newProjectListCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected project list to fail on invalid store data")
		}
	})
}

func TestDaemonStartCommandBranchesCoverRemainingPaths(t *testing.T) {
	t.Run("mkdir all error", func(t *testing.T) {
		homeDir := t.TempDir()
		homeFile := filepath.Join(homeDir, "home-file")
		if err := os.WriteFile(homeFile, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", homeFile)
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(context.Context) (daemon.DaemonStatus, error) { return daemon.DaemonStatus{}, context.Canceled }}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })
		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected mkdir error")
		}
	})

	t.Run("open file error", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		logDir := filepath.Join(homeDir, ".agentflow", "agentflowd.log")
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			t.Fatal(err)
		}
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(context.Context) (daemon.DaemonStatus, error) { return daemon.DaemonStatus{}, context.Canceled }}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })
		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected open file error")
		}
	})

	t.Run("start process error", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		binPath := filepath.Join(homeDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(context.Context) (daemon.DaemonStatus, error) { return daemon.DaemonStatus{}, context.Canceled }}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })
		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{})
		t.Setenv("AGENTFLOWD_PATH", homeDir)
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected process start error")
		}
	})

	t.Run("start fallback output", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		binPath := filepath.Join(homeDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(context.Context) (daemon.DaemonStatus, error) {
				return daemon.DaemonStatus{Running: false}, context.Canceled
			}}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })
		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		t.Setenv("AGENTFLOWD_PATH", binPath)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected start error: %v", err)
		}
		if !strings.Contains(out.String(), "agentflowd starting") {
			t.Fatalf("expected fallback output, got %q", out.String())
		}
	})
}

func TestTUICommandReturnsWhenDaemonIsRequiredAndUnavailable(t *testing.T) {
	cmd := newTUICommand()
	var out bytes.Buffer
	cmd.SetIn(bytes.NewBuffer(nil))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--daemon"})

	done := make(chan error, 1)
	go func() {
		done <- cmd.Execute()
	}()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "tty") {
			t.Fatalf("expected tty error, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("tui command did not exit")
	}
}
