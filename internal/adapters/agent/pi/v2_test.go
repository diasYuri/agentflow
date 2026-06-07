package pi

import (
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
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
