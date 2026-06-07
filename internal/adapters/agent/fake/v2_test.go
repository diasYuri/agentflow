package fake

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
)

type collectingSink struct {
	events []agentv2.Event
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
