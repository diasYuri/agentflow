package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/agentv2/contract"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func TestRunV2StreamsSessionAndStructuredResult(t *testing.T) {
	path := writeV2FakeCodex(t, t.TempDir(), `printf '%s\n' '{"type":"thread.started","thread_id":"thread-1"}'
printf '%s\n' '{"type":"item.completed","item":{"id":"msg-1","type":"agent_message","text":"{\"status\":\"ok\"}"}}'
printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":5}}'`)
	sink := &v2CodexSink{}
	result, err := New(path).RunV2(context.Background(), agentv2.Request{
		Provider:     "codex",
		Prompt:       "respond",
		OutputSchema: map[string]any{"type": "object"},
	}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.Session == nil || result.Session.Token != "thread-1" {
		t.Fatalf("unexpected session: %#v", result.Session)
	}
	if result.JSON == nil || result.Usage == nil || result.Usage.TotalTokens != 8 {
		t.Fatalf("unexpected structured result: %#v", result)
	}
	contract.AssertStreamingSuccess(t, result, sink.events)
}

func TestRunV2ReturnsCancelledWhenContextEnds(t *testing.T) {
	path := writeV2FakeCodex(t, t.TempDir(), "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := New(path).RunV2(ctx, agentv2.Request{Provider: "codex", Prompt: "respond"}, nil)
	if providerErr := ports.AsProviderError(err); providerErr == nil || providerErr.Kind != ports.ProviderErrorCancelled || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancelled provider error, got %v", err)
	}
}

func writeV2FakeCodex(t *testing.T, dir string, body string) string {
	t.Helper()
	path := filepath.Join(dir, "codex-fake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type v2CodexSink struct {
	events []agentv2.Event
}

func (s *v2CodexSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}
