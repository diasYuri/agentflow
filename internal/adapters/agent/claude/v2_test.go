package claude

import (
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestBuildV2ArgsUsesResumeAndSchema(t *testing.T) {
	args, err := buildV2Args(agentv2.Request{
		Model:        "sonnet",
		System:       "system prompt",
		OutputSchema: map[string]any{"type": "object"},
		Sandbox:      workflow.SandboxSpec{Mode: "read-only"},
	}, "session-123")
	if err != nil {
		t.Fatalf("buildV2Args() error = %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--output-format stream-json", "--resume session-123", "--model sonnet", "--append-system-prompt system prompt", "--json-schema"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q missing %q", joined, want)
		}
	}
}

func TestContinuePrompt(t *testing.T) {
	if got := continuePrompt("keep going"); got != "keep going" {
		t.Fatalf("continuePrompt() = %q", got)
	}
	if got := continuePrompt("   "); got != "continue" {
		t.Fatalf("continuePrompt() = %q", got)
	}
}
