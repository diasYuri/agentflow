package opencode

import (
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestBuildV2ArgsUsesSessionAndContinue(t *testing.T) {
	args, err := buildV2Args(agentv2.Request{Model: "gpt-4.1", Sandbox: workflow.SandboxSpec{Mode: "workspace-write"}}, "session-123")
	if err != nil {
		t.Fatalf("buildV2Args() error = %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"run --format json --print-logs=false", "--session session-123", "--model gpt-4.1", "--dangerously-skip-permissions"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q missing %q", joined, want)
		}
	}

	args, err = buildV2Args(agentv2.Request{Session: &agentv2.Session{ID: "existing"}}, "")
	if err != nil {
		t.Fatalf("buildV2Args() error = %v", err)
	}
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "--continue") {
		t.Fatalf("args %q missing --continue", joined)
	}
}

func TestExtractOpenCodeSessionToken(t *testing.T) {
	token := extractOpenCodeSessionToken(map[string]any{"session": map[string]any{"info": map[string]any{"session_id": "abc"}}})
	if token != "abc" {
		t.Fatalf("extractOpenCodeSessionToken() = %q", token)
	}
}

func TestContinuePrompt(t *testing.T) {
	if got := continuePrompt("resume"); got != "resume" {
		t.Fatalf("continuePrompt() = %q", got)
	}
	if got := continuePrompt("   "); got != "continue" {
		t.Fatalf("continuePrompt() = %q", got)
	}
}
