package fake

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

type collectingSink struct {
	events []agentv2.Event
}

func TestRunV2PreservesV1FakeResultContract(t *testing.T) {
	p := New()
	p.Responses["node-1"] = ports.AgentResult{Text: "configured", JSON: map[string]any{"ok": true}, Usage: &ports.Usage{TotalTokens: 3}}
	result, err := p.RunV2(context.Background(), agentv2.Request{Provider: "fake", NodeID: "node-1", Prompt: "ignored"}, agentv2.NoopSink{})
	if err != nil {
		t.Fatalf("RunV2() error = %v", err)
	}
	if result.Text != "configured" || result.JSON.(map[string]any)["ok"] != true || result.Usage.TotalTokens != 3 {
		t.Fatalf("result = %#v", result)
	}
}

func TestRunUsesProviderResponseWhenNodeIDIsEmpty(t *testing.T) {
	p := New()
	p.Responses["goal-resolver"] = ports.AgentResult{Text: "refined"}
	result, err := p.Run(context.Background(), ports.AgentRequest{Provider: "goal-resolver"})
	if err != nil || result.Text != "refined" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func (s *collectingSink) Emit(_ context.Context, event agentv2.Event) error {
	s.events = append(s.events, event)
	return nil
}

func TestRunV2EmitsSessionAndResult(t *testing.T) {
	p := New()
	sink := &collectingSink{}
	res, err := p.RunV2(context.Background(), agentv2.Request{Provider: "fake", NodeID: "node-1", Prompt: "hello"}, sink)
	if err != nil {
		t.Fatalf("RunV2() error = %v", err)
	}
	if res.Session == nil || res.Session.Token == "" {
		t.Fatalf("expected session token in result")
	}
	if len(sink.events) < 4 {
		t.Fatalf("expected events, got %d", len(sink.events))
	}
	if sink.events[0].Kind != agentv2.KindSessionStarted || sink.events[len(sink.events)-1].Kind != agentv2.KindTurnCompleted {
		t.Fatalf("unexpected event kinds: %#v", sink.events)
	}
}
