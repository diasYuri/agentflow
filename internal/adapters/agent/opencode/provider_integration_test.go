//go:build opencode_integration

package opencode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestProviderRunsAgainstRealOpencode(t *testing.T) {
	requireOpencodeAvailable(t)

	provider := New(os.Getenv("OPENCODE_PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	result, err := provider.Run(ctx, ports.AgentRequest{
		Prompt:  "Return JSON matching the schema. Use the literal string \"ok\" for the answer field.",
		Sandbox: workflow.SandboxSpec{Mode: "read-only"},
		OutputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"answer": map[string]any{"type": "string"},
			},
			"required":             []any{"answer"},
			"additionalProperties": false,
		},
	})
	if err != nil {
		t.Fatalf("real opencode run failed: %v", err)
	}

	if result.Text == "" {
		t.Fatalf("expected non-empty text, got %+v", result)
	}
	if result.JSON == nil {
		t.Fatalf("expected structured JSON result, got %#v", result.JSON)
	}
}

func requireOpencodeAvailable(t *testing.T) {
	t.Helper()
	if strings.TrimSpace(os.Getenv("OPENCODE_PATH")) != "" {
		return
	}
	if _, err := exec.LookPath("opencode"); err == nil {
		return
	} else if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("look up opencode: %v", err)
	}
	t.Skip("set OPENCODE_PATH or install opencode to run opencode integration tests")
}
