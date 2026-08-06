package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/agentv2/contract"
	"github.com/diasYuri/agentflow/internal/core/ports"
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

func TestRunV2StreamsSessionAndStructuredResult(t *testing.T) {
	path := writeV2ClaudeScript(t, `printf '%s\n' '{"type":"system","subtype":"init","session_id":"session-1","model":"test"}'
printf '%s\n' '{"type":"assistant","session_id":"session-1","message":{"content":[{"type":"text","text":"{\"status\":\"ok\"}"}]}}'
printf '%s\n' '{"type":"result","session_id":"session-1","result":"{\"status\":\"ok\"}","usage":{"input_tokens":2,"output_tokens":3}}'`)
	sink := &v2ClaudeSink{}
	result, err := New(path).RunV2(context.Background(), agentv2.Request{RunID: "run", NodeID: "node", Provider: "claude", Prompt: "hello", OutputSchema: map[string]any{"type": "object"}}, sink)
	if err != nil {
		t.Fatalf("RunV2() error = %v", err)
	}
	if result.Session == nil || result.Session.Token != "session-1" || result.JSON.(map[string]any)["status"] != "ok" {
		t.Fatalf("result = %#v", result)
	}
	contract.AssertStreamingSuccess(t, result, sink.events)
}

func TestRunV2ReturnsCancelledWhenContextEnds(t *testing.T) {
	path := writeV2ClaudeScript(t, "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := New(path).RunV2(ctx, agentv2.Request{Provider: "claude", Prompt: "hello"}, agentv2.NoopSink{})
	providerErr := ports.AsProviderError(err)
	if providerErr == nil || providerErr.Kind != ports.ProviderErrorCancelled || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunV2() error = %v", err)
	}
}

type v2ClaudeSink struct{ events []agentv2.Event }

func (s *v2ClaudeSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}

func writeV2ClaudeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
