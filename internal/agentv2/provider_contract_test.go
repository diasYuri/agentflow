package agentv2_test

import (
	"context"
	"testing"

	claudeagent "github.com/diasYuri/agentflow/internal/adapters/agent/claude"
	codexagent "github.com/diasYuri/agentflow/internal/adapters/agent/codex"
	fakeagent "github.com/diasYuri/agentflow/internal/adapters/agent/fake"
	opencodeagent "github.com/diasYuri/agentflow/internal/adapters/agent/opencode"
	piagent "github.com/diasYuri/agentflow/internal/adapters/agent/pi"
	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func TestProviderV2ValidationContract(t *testing.T) {
	tests := []struct {
		name     string
		provider agentv2.Provider
	}{
		{name: "codex", provider: codexagent.New("")},
		{name: "claude", provider: claudeagent.New("")},
		{name: "pi", provider: piagent.New("")},
		{name: "opencode", provider: opencodeagent.New("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.provider.RunV2(context.Background(), agentv2.Request{Provider: tt.name}, agentv2.NoopSink{})
			providerErr := ports.AsProviderError(err)
			if providerErr == nil || providerErr.Kind != ports.ProviderErrorValidationFailed {
				t.Fatalf("RunV2() error = %v, want validation provider error", err)
			}
		})
	}
}

func TestFakeProviderV2StreamingContract(t *testing.T) {
	provider := fakeagent.New()
	sink := &contractSink{}
	result, err := provider.RunV2(context.Background(), agentv2.Request{RunID: "run", NodeID: "node", Provider: "fake", Prompt: "hello", OutputSchema: map[string]any{"type": "string"}}, sink)
	if err != nil {
		t.Fatalf("RunV2() error = %v", err)
	}
	if result.Session == nil || result.Session.ID == "" || result.Session.Token == "" {
		t.Fatalf("result session = %#v", result.Session)
	}
	want := []agentv2.Kind{agentv2.KindSessionStarted, agentv2.KindTurnStarted, agentv2.KindTurnDelta, agentv2.KindTurnCompleted}
	if len(sink.events) != len(want) {
		t.Fatalf("events = %#v", sink.events)
	}
	for i, kind := range want {
		if sink.events[i].Kind != kind || sink.events[i].RunID != "run" || sink.events[i].NodeID != "node" {
			t.Fatalf("event[%d] = %#v", i, sink.events[i])
		}
	}
}

type contractSink struct {
	events []agentv2.Event
}

func (s *contractSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}
