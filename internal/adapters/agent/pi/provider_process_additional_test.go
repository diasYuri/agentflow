package pi

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

func TestShouldCoverProcessAndProcessErrorFormatting(t *testing.T) {
	t.Run("should return context errors and stderr output from finishWithError", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cmd := exec.Command("sh", "-c", "sleep 5")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waited := false
		err := finishWithError(ctx, cmd, &waited, "stderr line one\nstderr line two", "run pi prompt", errors.New("boom"))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context cancellation, got %v", err)
		}
		if !waited {
			t.Fatal("expected waited flag to be set")
		}
	})

	t.Run("should include stderr when the process exits with an error", func(t *testing.T) {
		ctx := context.Background()
		cmd := exec.Command("sh", "-c", "sleep 5")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waited := false
		err := finishWithError(ctx, cmd, &waited, "stderr", "run pi prompt", errors.New("boom"))
		if err == nil || !strings.Contains(err.Error(), "run pi prompt: boom: stderr=\"stderr\"") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("should expose waitErr and ctxErr from waitForProcess", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 7")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitErr, ctxErr := waitForProcess(context.Background(), cmd)
		if waitErr == nil || ctxErr != nil {
			t.Fatalf("unexpected wait result: %v %v", waitErr, ctxErr)
		}

		cmd = exec.Command("sh", "-c", "sleep 5")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		waitErr, ctxErr = waitForProcess(ctx, cmd)
		if ctxErr == nil {
			t.Fatal("expected context error")
		}
		_ = waitErr
	})
}

func TestShouldRunProvider_coverRetryStatsAndExitPaths(t *testing.T) {
	runScenario := func(t *testing.T, mode string, req ports.AgentRequest, wantErr string) {
		t.Helper()
		dir := t.TempDir()
		provider := New(writeScenarioPi(t, dir, mode))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		result, err := provider.Run(ctx, req)
		if wantErr == "" {
			if err != nil {
				t.Fatal(err)
			}
			if result.Usage == nil || result.Usage.TotalTokens != 7 {
				t.Fatalf("unexpected result usage: %#v", result.Usage)
			}
			return
		}
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("expected error containing %q, got %v", wantErr, err)
		}
	}

	t.Run("should surface retry execution failures", func(t *testing.T) {
		runScenario(t, "retry-run-error", ports.AgentRequest{
			Prompt: "build the plan",
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status": map[string]any{"type": "string"},
				},
				"required": []any{"status"},
			},
		}, "run pi structured output retry")
	})

	t.Run("should surface agent errors returned from retry turns", func(t *testing.T) {
		runScenario(t, "retry-empty-agent-error", ports.AgentRequest{
			Prompt: "build the plan",
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"status": map[string]any{"type": "string"},
				},
				"required": []any{"status"},
			},
		}, "Connection error.")
	})

	t.Run("should surface stats rpc failures", func(t *testing.T) {
		runScenario(t, "stats-error", ports.AgentRequest{Prompt: "hello"}, "get pi session stats")
	})

	t.Run("should surface non-zero exit errors after a successful run", func(t *testing.T) {
		runScenario(t, "exit-nonzero", ports.AgentRequest{Prompt: "hello"}, "run pi:")
	})

	t.Run("should return context errors when the process outlives the context", func(t *testing.T) {
		dir := t.TempDir()
		provider := New(writeScenarioPi(t, dir, "wait-timeout"))
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()

		_, err := provider.Run(ctx, ports.AgentRequest{Prompt: "hello"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected deadline exceeded, got %v", err)
		}
	})
}
