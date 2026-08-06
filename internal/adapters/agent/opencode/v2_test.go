package opencode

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

func TestRunV2StreamsSessionAndStructuredResult(t *testing.T) {
	path := writeV2OpenCodeScript(t, `printf '%s\n' '{"type":"session.started","session_id":"session-1"}'
printf '%s\n' '{"type":"assistant","session_id":"session-1","text":"{\"status\":\"ok\"}"}'
printf '%s\n' '{"type":"result","session_id":"session-1","text":"{\"status\":\"ok\"}","usage":{"input_tokens":2,"output_tokens":3}}'`)
	sink := &v2OpenCodeSink{}
	result, err := New(path).RunV2(context.Background(), agentv2.Request{RunID: "run", NodeID: "node", Provider: "opencode", Prompt: "hello", OutputSchema: map[string]any{"type": "object"}}, sink)
	if err != nil {
		t.Fatalf("RunV2() error = %v", err)
	}
	if result.Session == nil || result.Session.Token != "session-1" || result.JSON.(map[string]any)["status"] != "ok" {
		t.Fatalf("result = %#v", result)
	}
	contract.AssertStreamingSuccess(t, result, sink.events)
}

func TestRunV2ReturnsCancelledWhenContextEnds(t *testing.T) {
	path := writeV2OpenCodeScript(t, "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := New(path).RunV2(ctx, agentv2.Request{Provider: "opencode", Prompt: "hello"}, agentv2.NoopSink{})
	providerErr := ports.AsProviderError(err)
	if providerErr == nil || providerErr.Kind != ports.ProviderErrorCancelled || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RunV2() error = %v", err)
	}
}

type v2OpenCodeSink struct{ events []agentv2.Event }

func (s *v2OpenCodeSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}

func writeV2OpenCodeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
