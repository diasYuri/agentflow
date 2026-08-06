package pi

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

func TestContinuePrompt(t *testing.T) {
	if got := continuePrompt("keep going"); got != "keep going" {
		t.Fatalf("continuePrompt() = %q", got)
	}
	if got := continuePrompt("   "); got != "continue" {
		t.Fatalf("continuePrompt() = %q", got)
	}
}

func TestConvertPiEvents(t *testing.T) {
	events := convertPiEvents([]ports.AgentEvent{{Type: "agent_start"}, {Type: "message_update"}})
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if events[0].Kind != agentv2.KindTurnDelta || events[0].Metadata["type"] != "agent_start" {
		t.Fatalf("unexpected first event: %#v", events[0])
	}
}

func TestRunV2StreamsSessionAndStructuredResult(t *testing.T) {
	provider := New(writeFakePi(t, t.TempDir(), fakePiSuccess))
	sink := &v2PiSink{}
	result, err := provider.RunV2(context.Background(), agentv2.Request{
		RunID:        "run-1",
		NodeID:       "agent",
		Provider:     "pi",
		Prompt:       "respond",
		OutputSchema: map[string]any{"type": "object"},
	}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.Session == nil || result.Session.Token != "contract-session" {
		t.Fatalf("unexpected session: %#v", result.Session)
	}
	if result.JSON == nil || result.Usage == nil || result.Usage.TotalTokens != 18 {
		t.Fatalf("unexpected structured result: %#v", result)
	}
	contract.AssertStreamingSuccess(t, result, sink.events)
}

func TestRunV2ReturnsCancelledWhenContextEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pi-sleep")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 5\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := New(path).RunV2(ctx, agentv2.Request{Provider: "pi", Prompt: "respond"}, nil)
	if providerErr := ports.AsProviderError(err); providerErr == nil || providerErr.Kind != ports.ProviderErrorCancelled || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancelled provider error, got %v", err)
	}
}

type v2PiSink struct {
	events []agentv2.Event
}

func (s *v2PiSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}
