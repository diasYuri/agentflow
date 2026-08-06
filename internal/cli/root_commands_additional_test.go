package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func TestRunAndWorkflowRunCommandsCoverLocalAndDaemonModes(t *testing.T) {
	workflowPath := setupDaemonRunWorkflow(t)

	t.Run("run dry run", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "daemon-run", "--dry-run"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected dry-run error: %v\n%s", err, out.String())
		}
		got := out.String()
		for _, want := range []string{`"workflow": "daemon-run"`, `"order":`, `"nodes":`} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in dry-run output:\n%s", want, got)
			}
		}
	})

	t.Run("run interactive", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "daemon-run", "-it"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected interactive run error: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "run_id:") || !strings.Contains(out.String(), "status:") {
			t.Fatalf("expected run summary output, got %q", out.String())
		}
	})

	t.Run("run interactive invalid runtime config", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "daemon-run", "-it", "--fake-provider-path", "/no/such/provider.json"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected interactive run to fail with invalid runtime configuration")
		}
	})

	t.Run("run daemon invalid input json", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"run", "daemon-run", "--input-json", "/no/such/input.json"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon run to fail for missing input JSON")
		}
	})

	t.Run("workflow run daemon", func(t *testing.T) {
		var got daemon.RunWorkflowRequest
		oldClient := newWorkflowRunClient
		newWorkflowRunClient = func(socketPath string) workflowRunClient {
			return workflowRunClientFunc(func(ctx context.Context, req daemon.RunWorkflowRequest) (daemon.RunWorkflowResponse, error) {
				got = req
				return daemon.RunWorkflowResponse{Run: daemon.WorkflowRun{ID: "run-1", RunDir: "/tmp/run-1", Status: "created"}}, nil
			})
		}
		t.Cleanup(func() { newWorkflowRunClient = oldClient })

		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "daemon-run"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected daemon run error: %v\n%s", err, out.String())
		}
		if got.WorkflowRef != workflowPath {
			t.Fatalf("expected workflow ref %q, got %q", workflowPath, got.WorkflowRef)
		}
		wantWorkingDir := filepath.Clean(filepath.Dir(filepath.Dir(filepath.Dir(workflowPath))))
		if got.WorkingDir != wantWorkingDir {
			t.Fatalf("expected working dir %q, got %q", wantWorkingDir, got.WorkingDir)
		}
		if !strings.Contains(out.String(), "Run") || !strings.Contains(out.String(), "run_id: run-1") {
			t.Fatalf("expected run block output, got %q", out.String())
		}
	})

	t.Run("workflow run interactive", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "daemon-run", "-it"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected interactive workflow run error: %v\n%s", err, out.String())
		}
		if !strings.Contains(out.String(), "run_id:") || !strings.Contains(out.String(), "status:") {
			t.Fatalf("expected local workflow run output, got %q", out.String())
		}
	})

	t.Run("workflow run interactive invalid runtime config", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "daemon-run", "-it", "--fake-provider-path", "/no/such/provider.json"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected workflow run to fail with invalid runtime configuration")
		}
	})

	t.Run("workflow run daemon invalid input json", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "run", "daemon-run", "--input-json", "/no/such/input.json"})

		if err := cmd.Execute(); err == nil {
			t.Fatal("expected workflow run to fail for missing input JSON")
		}
	})
}

func TestWorkflowManagementAndDaemonCommandsCoverBranches(t *testing.T) {
	var run daemon.WorkflowRun
	run.ID = "run-1"
	run.Workflow = "demo"
	run.RunDir = "/tmp/run-1"
	run.Status = "failed"
	run.StartedAt = time.Now().Add(-time.Minute)
	run.FinishedAt = time.Now()
	run.CurrentStep = "ship"
	run.CompletedSteps = []string{"setup"}
	run.PendingSteps = []string{"review"}
	run.TotalSteps = 2
	run.Tag = "release"
	run.PauseReason = "waiting"
	run.ApprovalNodeID = "approve-node"
	run.ApprovalMessage = "approve the run"
	run.ApprovalAt = time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	run.ResumeCount = 2
	run.Error = "boom"
	run.FailureReason = "failed node"
	run.TerminalError = "terminal boom"

	oldDaemonClient := newDaemonClient
	newDaemonClient = func(socketPath string) workflowDaemonClient {
		return workflowDaemonClientFunc{
			list: func(ctx context.Context) (daemon.ListWorkflowsResponse, error) {
				return daemon.ListWorkflowsResponse{Runs: []daemon.WorkflowRun{run}}, nil
			},
			workflowStatus: func(ctx context.Context, id string) (daemon.RunWorkflowResponse, error) {
				if id == "bad" {
					return daemon.RunWorkflowResponse{}, context.Canceled
				}
				return daemon.RunWorkflowResponse{Run: run}, nil
			},
			workflowLogs: func(ctx context.Context, id string) (daemon.LogsResponse, error) {
				if id == "bad" {
					return daemon.LogsResponse{}, context.Canceled
				}
				return daemon.LogsResponse{RunID: id, Lines: []string{"line-1", "line-2"}}, nil
			},
			workflowArtifacts: func(ctx context.Context, id string) (daemon.WorkflowArtifactsResponse, error) {
				if id == "bad" {
					return daemon.WorkflowArtifactsResponse{}, context.Canceled
				}
				return daemon.WorkflowArtifactsResponse{RunID: id, Artifacts: []daemon.WorkflowArtifactDTO{{ID: "artifact-1", Name: "artifact-1", MediaType: "text/plain", SizeBytes: 12}}}, nil
			},
			workflowArtifact: func(ctx context.Context, runID, artifactID string) (daemon.WorkflowArtifactResponse, error) {
				if runID == "bad" || artifactID == "bad" {
					return daemon.WorkflowArtifactResponse{}, context.Canceled
				}
				return daemon.WorkflowArtifactResponse{ID: artifactID, Name: artifactID, SizeBytes: 12, MediaType: "text/plain", Kind: "output", IsText: true, TextContent: "hello"}, nil
			},
			artifactPath: func(ctx context.Context, runID, artifactID string) (string, error) {
				if runID == "bad" || artifactID == "bad" {
					return "", context.Canceled
				}
				return "/tmp/run-1/artifacts/artifact-1.txt", nil
			},
			cancelWorkflow: func(ctx context.Context, id string) (daemon.CancelWorkflowResponse, error) {
				if id == "bad" {
					return daemon.CancelWorkflowResponse{}, context.Canceled
				}
				return daemon.CancelWorkflowResponse{Run: run}, nil
			},
			pauseWorkflow: func(ctx context.Context, id string) (daemon.PauseWorkflowResponse, error) {
				if id == "bad" {
					return daemon.PauseWorkflowResponse{}, context.Canceled
				}
				return daemon.PauseWorkflowResponse{Run: run}, nil
			},
			resumeWorkflow: func(ctx context.Context, id string) (daemon.ResumeWorkflowResponse, error) {
				if id == "bad" {
					return daemon.ResumeWorkflowResponse{}, context.Canceled
				}
				return daemon.ResumeWorkflowResponse{Run: run}, nil
			},
			approveWorkflow: func(ctx context.Context, id string) (daemon.ApproveWorkflowResponse, error) {
				if id == "bad" {
					return daemon.ApproveWorkflowResponse{}, context.Canceled
				}
				return daemon.ApproveWorkflowResponse{Run: run}, nil
			},
			rejectWorkflow: func(ctx context.Context, id string) (daemon.RejectWorkflowResponse, error) {
				if id == "bad" {
					return daemon.RejectWorkflowResponse{}, context.Canceled
				}
				return daemon.RejectWorkflowResponse{Run: run}, nil
			},
			workflowSummary: func(ctx context.Context, id string) (daemon.WorkflowSummaryResponse, error) {
				if id == "bad" {
					return daemon.WorkflowSummaryResponse{}, context.Canceled
				}
				return daemon.WorkflowSummaryResponse{RunID: id, Summary: corerun.Summary{RunID: id, Workflow: "demo", Status: "success", StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, AgentCalls: 2, BashCalls: 3, FailedNodes: 1, Retries: 1, ArtifactCount: 4}}, nil
			},
			workflowTimeline: func(ctx context.Context, id string, cursor int, limit int) (daemon.WorkflowTimelineResponse, error) {
				if id == "bad" {
					return daemon.WorkflowTimelineResponse{}, context.Canceled
				}
				return daemon.WorkflowTimelineResponse{RunID: id, Entries: []corerun.TimelineEntry{{Timestamp: run.StartedAt, Type: "run.started"}}, NextCursor: 1}, nil
			},
			workflowInspect: func(ctx context.Context, id string) (daemon.WorkflowInspectResponse, error) {
				if id == "bad" {
					return daemon.WorkflowInspectResponse{}, context.Canceled
				}
				return daemon.WorkflowInspectResponse{RunID: id, Workflow: "demo", Status: "failed", StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, TotalSteps: 2, FailedNodes: 1, Retries: 2, AgentCalls: 3, BashCalls: 4, NodeCount: 5, ArtifactCount: 6}, nil
			},
			status: func(ctx context.Context) (daemon.DaemonStatus, error) {
				return daemon.DaemonStatus{Running: true, PID: 123, Socket: "/tmp/agentflowd.sock", Runs: 2}, nil
			},
			stop: func(ctx context.Context) (daemon.StopResponse, error) {
				return daemon.StopResponse{}, nil
			},
		}
	}
	t.Cleanup(func() { newDaemonClient = oldDaemonClient })

	t.Run("workflow logs", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "logs", "run-1"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected logs error: %v", err)
		}
		if !strings.Contains(out.String(), "line-1") || !strings.Contains(out.String(), "line-2") {
			t.Fatalf("expected log lines, got %q", out.String())
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "logs", "bad"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected logs command to fail for bad id")
		}
	})

	t.Run("workflow artifacts", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "artifacts", "run-1", "--output", "json"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected artifacts error: %v", err)
		}
		if !strings.Contains(out.String(), `"artifact-1"`) {
			t.Fatalf("expected artifact json output, got %q", out.String())
		}
	})

	t.Run("workflow artifact", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "artifact", "show", "run-1", "artifact-1"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected artifact show error: %v", err)
		}
		if !strings.Contains(out.String(), "artifact-1") || !strings.Contains(out.String(), "Content") {
			t.Fatalf("expected artifact output, got %q", out.String())
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "artifact", "path", "run-1", "artifact-1"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected artifact path error: %v", err)
		}
		if !strings.Contains(out.String(), "/tmp/run-1/artifacts/artifact-1.txt") {
			t.Fatalf("expected artifact path, got %q", out.String())
		}
	})

	t.Run("workflow control", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"workflow", "cancel", "run-1"}, "Run"},
			{[]string{"workflow", "pause", "run-1"}, "pause_reason: waiting"},
			{[]string{"workflow", "resume", "run-1"}, "resume_count: 2"},
			{[]string{"workflow", "approve", "run-1"}, "approval_node: approve-node"},
			{[]string{"workflow", "reject", "run-1"}, "failure_reason: failed node"},
			{[]string{"workflow", "summary", "run-1"}, "Workflow summary"},
			{[]string{"workflow", "timeline", "run-1"}, "Workflow timeline"},
			{[]string{"workflow", "inspect", "run-1"}, "Workflow inspect"},
		} {
			var out bytes.Buffer
			cmd := NewRootCommand()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected error for %v: %v\n%s", tc.args, err, out.String())
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("expected %q in output for %v:\n%s", tc.want, tc.args, out.String())
			}
		}
	})

	t.Run("workflow control errors", func(t *testing.T) {
		for _, args := range [][]string{
			{"workflow", "artifacts", "bad"},
			{"workflow", "artifact", "show", "bad", "bad"},
			{"workflow", "artifact", "path", "bad", "bad"},
			{"workflow", "cancel", "bad"},
			{"workflow", "pause", "bad"},
			{"workflow", "resume", "bad"},
			{"workflow", "approve", "bad"},
			{"workflow", "reject", "bad"},
			{"workflow", "summary", "bad"},
			{"workflow", "timeline", "bad"},
			{"workflow", "inspect", "bad"},
			{"workflow", "status", "bad"},
		} {
			var out bytes.Buffer
			cmd := NewRootCommand()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(args)
			if err := cmd.Execute(); err == nil {
				t.Fatalf("expected %v to fail", args)
			}
		}
	})

	t.Run("workflow status and watch", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "status", "run-1", "--no-color"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected status error: %v", err)
		}
		if !strings.Contains(out.String(), "Workflow status") || !strings.Contains(out.String(), "pause_reason: waiting") {
			t.Fatalf("expected status output, got %q", out.String())
		}

		out.Reset()
		oldInterval := workflowWatchInterval
		workflowWatchInterval = time.Millisecond
		t.Cleanup(func() { workflowWatchInterval = oldInterval })
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"workflow", "watch", "run-1", "--output", "json"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected watch error: %v", err)
		}
		if !strings.Contains(strings.TrimSpace(out.String()), `"id":"run-1"`) {
			t.Fatalf("expected json watch output, got %q", out.String())
		}
	})

	t.Run("daemon", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"daemon", "status"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected daemon status error: %v", err)
		}
		if !strings.Contains(out.String(), "agentflowd status") || !strings.Contains(out.String(), "pid: 123") {
			t.Fatalf("expected daemon status output, got %q", out.String())
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"daemon", "stop"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected daemon stop error: %v", err)
		}
		if !strings.Contains(out.String(), "agentflowd stopping") {
			t.Fatalf("expected daemon stop output, got %q", out.String())
		}

		oldClient := newDaemonClient
		newDaemonClient = func(socketPath string) workflowDaemonClient {
			return workflowDaemonClientFunc{
				status: func(ctx context.Context) (daemon.DaemonStatus, error) {
					return daemon.DaemonStatus{}, context.Canceled
				},
				stop: func(ctx context.Context) (daemon.StopResponse, error) {
					return daemon.StopResponse{}, context.Canceled
				},
			}
		}
		t.Cleanup(func() { newDaemonClient = oldClient })

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"daemon", "status"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon status to fail")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"daemon", "stop"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected daemon stop to fail")
		}
	})
}

func TestProjectValidateGraphAndDryRunCommandsCoverErrorBranches(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "home"))
	oldwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldwd) })

	workflowDir := filepath.Join(dir, ".agentflow", "workflows")
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatal(err)
	}
	workflowPath := filepath.Join(workflowDir, "demo.yaml")
	if err := os.WriteFile(workflowPath, []byte("version: \"1\"\nname: demo\nnodes:\n  - id: ok\n    kind: noop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	badProvider := filepath.Join(dir, "bad-provider.json")
	if err := os.WriteFile(badProvider, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("project commands", func(t *testing.T) {
		projectRoot := filepath.Join(dir, "project-root")
		if err := os.MkdirAll(projectRoot, 0o755); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"project", "list"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected empty project list error: %v", err)
		}
		if !strings.Contains(out.String(), "No projects") {
			t.Fatalf("expected empty project list message, got %q", out.String())
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"project", "add", "demo", projectRoot})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected project add error: %v", err)
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"project", "add", "demo", projectRoot})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected duplicate project add to fail")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"project", "remove", "demo"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected project remove error: %v", err)
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"project", "remove", "demo"})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected missing project removal to fail")
		}
	})

	t.Run("validate graph dry-run", func(t *testing.T) {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"validate", workflowPath, "--fake-provider-path", badProvider})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected validate to fail with invalid runtime configuration")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"validate", filepath.Join(dir, "missing.yaml")})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected validate to fail for a missing workflow")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"graph", workflowPath, "--format", "dot"})
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unsupported graph format") {
			t.Fatalf("expected unsupported graph format error, got %v", err)
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"graph", workflowPath, "--fake-provider-path", badProvider})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected graph to fail with invalid runtime configuration")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"graph", filepath.Join(dir, "missing.yaml")})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected graph to fail for a missing workflow")
		}

		out.Reset()
		cmd = NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"dry-run", workflowPath, "--fake-provider-path", badProvider})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected dry-run to fail with invalid runtime configuration")
		}
	})

	t.Run("daemon start branches", func(t *testing.T) {
		t.Run("already running", func(t *testing.T) {
			oldClient := newDaemonClient
			defer func() { newDaemonClient = oldClient }()
			newDaemonClient = func(socketPath string) workflowDaemonClient {
				return workflowDaemonClientFunc{
					status: func(ctx context.Context) (daemon.DaemonStatus, error) {
						return daemon.DaemonStatus{Running: true, PID: 99, Socket: "/tmp/socket"}, nil
					},
				}
			}
			var out bytes.Buffer
			cmd := NewRootCommand()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"daemon", "start"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected daemon start error: %v", err)
			}
			if !strings.Contains(out.String(), "agentflowd already running") {
				t.Fatalf("expected already running message, got %q", out.String())
			}
		})

		t.Run("launch and poll", func(t *testing.T) {
			oldClient := newDaemonClient
			defer func() { newDaemonClient = oldClient }()
			binDir := t.TempDir()
			binPath := filepath.Join(binDir, "agentflowd")
			if err := os.WriteFile(binPath, []byte("#!/bin/sh\nsleep 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AGENTFLOWD_PATH", binPath)
			statusCalls := 0
			newDaemonClient = func(socketPath string) workflowDaemonClient {
				return workflowDaemonClientFunc{
					status: func(ctx context.Context) (daemon.DaemonStatus, error) {
						statusCalls++
						if statusCalls == 1 {
							return daemon.DaemonStatus{}, context.Canceled
						}
						return daemon.DaemonStatus{Running: true, PID: 100, Socket: "/tmp/socket"}, nil
					},
				}
			}
			var out bytes.Buffer
			cmd := NewRootCommand()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"daemon", "start"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("unexpected daemon start error: %v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), "agentflowd started") {
				t.Fatalf("expected started message, got %q", out.String())
			}
		})

		t.Run("missing binary", func(t *testing.T) {
			oldClient := newDaemonClient
			defer func() { newDaemonClient = oldClient }()
			t.Setenv("AGENTFLOWD_PATH", filepath.Join(t.TempDir(), "missing-agentflowd"))
			newDaemonClient = func(socketPath string) workflowDaemonClient {
				return workflowDaemonClientFunc{
					status: func(ctx context.Context) (daemon.DaemonStatus, error) {
						return daemon.DaemonStatus{}, context.Canceled
					},
				}
			}
			var out bytes.Buffer
			cmd := NewRootCommand()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"daemon", "start"})
			if err := cmd.Execute(); err == nil {
				t.Fatal("expected daemon start to fail when binary is unavailable")
			}
		})
	})
}
