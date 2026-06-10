package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/daemon"
	"github.com/spf13/cobra"
)

func TestRootCommandTreeResolverErrorBranches(t *testing.T) {
	t.Run("validate resolver error", func(t *testing.T) {
		var out bytes.Buffer
		cmd := newValidateCommand(&options{})
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := cmd.Flags().Set("project", "missing"); err != nil {
			t.Fatal(err)
		}
		cmd.SetArgs([]string{"definitely-not-present-8f01b4b2"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected validate to fail when the workflow cannot be resolved")
		}
	})

	t.Run("graph resolver error", func(t *testing.T) {
		var out bytes.Buffer
		cmd := newGraphCommand(&options{})
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if err := cmd.Flags().Set("project", "missing"); err != nil {
			t.Fatal(err)
		}
		cmd.SetArgs([]string{"definitely-not-present-8f01b4b2"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected graph to fail when the workflow cannot be resolved")
		}
	})
}

func TestRunWorkflowDryRunAndDaemonErrorBranches(t *testing.T) {
	t.Run("dry run resolver error", func(t *testing.T) {
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.Flags().String("working-dir", ".", "")
		if err := runWorkflowDryRun(cmd, "definitely-not-present-8f01b4b2", &options{project: "missing", workingDir: "."}); err == nil {
			t.Fatal("expected dry-run to fail when the workflow cannot be resolved")
		}
	})

	t.Run("daemon run resolver error", func(t *testing.T) {
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.Flags().String("working-dir", ".", "")
		if err := runWorkflowViaDaemon(cmd, "definitely-not-present-8f01b4b2", &options{project: "missing", workingDir: "."}); err == nil {
			t.Fatal("expected daemon run to fail when the workflow cannot be resolved")
		}
	})
}

func TestDaemonStartCommandErrorAndPollingBranches(t *testing.T) {
	t.Run("missing binary", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		t.Setenv("AGENTFLOWD_PATH", "")
		t.Setenv("PATH", t.TempDir())

		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(ctx context.Context) (daemon.DaemonStatus, error) {
				return daemon.DaemonStatus{}, context.Canceled
			}}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon start to fail when the binary cannot be found")
		}
	})

	t.Run("mkdir error", func(t *testing.T) {
		homeDir := t.TempDir()
		homeFile := filepath.Join(homeDir, "home-file")
		if err := os.WriteFile(homeFile, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", homeFile)

		binDir := t.TempDir()
		binPath := filepath.Join(binDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOWD_PATH", binPath)

		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(ctx context.Context) (daemon.DaemonStatus, error) {
				return daemon.DaemonStatus{}, context.Canceled
			}}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon start to fail when the log directory cannot be created")
		}
	})

	t.Run("open file error", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)

		binDir := t.TempDir()
		binPath := filepath.Join(binDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOWD_PATH", binPath)

		logPath := filepath.Join(homeDir, ".agentflow", "agentflowd.log")
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(logPath, 0o755); err != nil {
			t.Fatal(err)
		}

		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{status: func(ctx context.Context) (daemon.DaemonStatus, error) {
				return daemon.DaemonStatus{}, context.Canceled
			}}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon start to fail when the log file cannot be opened")
		}
	})

	t.Run("polls until running", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)

		binDir := t.TempDir()
		binPath := filepath.Join(binDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOWD_PATH", binPath)

		oldClient := newDaemonClient
		statusCalls := 0
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				status: func(ctx context.Context) (daemon.DaemonStatus, error) {
					statusCalls++
					if statusCalls <= 2 {
						return daemon.DaemonStatus{Running: false}, nil
					}
					return daemon.DaemonStatus{Running: true, PID: 321, Socket: "/tmp/agentflowd.sock"}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected daemon start error: %v\n%s", err, out.String())
		}
		if statusCalls < 2 {
			t.Fatalf("expected daemon start to poll again before succeeding, got %d calls", statusCalls)
		}
		if !strings.Contains(out.String(), "agentflowd started") {
			t.Fatalf("expected started output, got %q", out.String())
		}
	})

	t.Run("falls back to starting output", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)

		binDir := t.TempDir()
		binPath := filepath.Join(binDir, "agentflowd")
		if err := os.WriteFile(binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AGENTFLOWD_PATH", binPath)

		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				status: func(ctx context.Context) (daemon.DaemonStatus, error) {
					return daemon.DaemonStatus{Running: false}, nil
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		cmd := newDaemonStartCommand(&options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected daemon start error: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "agentflowd starting") {
			t.Fatalf("expected fallback output, got %q", out.String())
		}
	})
}
