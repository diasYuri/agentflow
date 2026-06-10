package agentchannel

import (
	"context"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentchannel/chatagent"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

func TestShould_reject_unconfigured_tool_call_recorders_when_sessions_are_missing(t *testing.T) {
	var rec *sessionToolCallRecorder
	if _, err := rec.Start(context.Background(), "agentflow.chat", nil); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected start configuration error, got %v", err)
	}
	if err := rec.Finish(context.Background(), "tool-1", chatagent.ToolCallSucceeded, nil, ""); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected finish configuration error, got %v", err)
	}
}

func TestShould_record_and_publish_tool_call_lifecycle_when_events_sink_is_present(t *testing.T) {
	projects := projectResolverStub{projects: map[string]app.Project{
		"demo": {Name: "demo", Path: "/demo"},
	}}
	_, sessions := newTestSessions(t, projects)
	sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sink := &recordingEvents{}
	rec := newSessionToolCallRecorder(sessions, sink, sess.ID, "message-1")

	id, err := rec.Start(context.Background(), "agentflow.chat", map[string]any{"session_id": sess.ID})
	if err != nil {
		t.Fatalf("start tool call: %v", err)
	}
	if id == "" {
		t.Fatal("expected tool call id")
	}
	toolCalls, err := sessions.ListToolCalls(context.Background(), sess.ID)
	if err != nil {
		t.Fatalf("list tool calls: %v", err)
	}
	if len(toolCalls) != 1 || toolCalls[0].Status != persistence.ToolCallStatusRunning {
		t.Fatalf("unexpected running call: %+v", toolCalls)
	}

	if err := rec.Finish(context.Background(), id, chatagent.ToolCallSucceeded, persistence.Message{ID: "assistant-1"}, ""); err != nil {
		t.Fatalf("finish tool call: %v", err)
	}
	toolCalls, err = sessions.ListToolCalls(context.Background(), sess.ID)
	if err != nil {
		t.Fatalf("list tool calls: %v", err)
	}
	if len(toolCalls) != 1 || toolCalls[0].Status != persistence.ToolCallStatusSucceeded || toolCalls[0].FinishedAt.IsZero() {
		t.Fatalf("unexpected finished call: %+v", toolCalls)
	}
	events := sink.snapshot()
	if len(events) != 2 {
		t.Fatalf("expected running and finished events, got %+v", events)
	}
	if call, ok := events[0].Payload.(persistence.ToolCall); !ok || call.Status != persistence.ToolCallStatusRunning {
		t.Fatalf("unexpected running payload: %+v", events[0].Payload)
	}
	if call, ok := events[1].Payload.(persistence.ToolCall); !ok || call.Status != persistence.ToolCallStatusSucceeded {
		t.Fatalf("unexpected finished payload: %+v", events[1].Payload)
	}
}

func TestShould_reload_tool_calls_or_fail_when_lifecycle_persistence_breaks(t *testing.T) {
	projects := projectResolverStub{projects: map[string]app.Project{
		"demo": {Name: "demo", Path: "/demo"},
	}}

	t.Run("should ignore publish events when no event sink is configured", func(t *testing.T) {
		_, sessions := newTestSessions(t, projects)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		rec := newSessionToolCallRecorder(sessions, nil, sess.ID, "message-1")
		id, err := rec.Start(context.Background(), "agentflow.chat", nil)
		if err != nil {
			t.Fatalf("start tool call: %v", err)
		}
		if err := rec.Finish(context.Background(), id, chatagent.ToolCallSucceeded, nil, ""); err != nil {
			t.Fatalf("finish tool call: %v", err)
		}
	})

	t.Run("should reload the stored call when finishing from a fresh recorder", func(t *testing.T) {
		_, sessions := newTestSessions(t, projects)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		sink := &recordingEvents{}
		first := newSessionToolCallRecorder(sessions, sink, sess.ID, "message-1")
		id, err := first.Start(context.Background(), "agentflow.chat", nil)
		if err != nil {
			t.Fatalf("start tool call: %v", err)
		}

		fresh := newSessionToolCallRecorder(sessions, sink, sess.ID, "message-1")
		if err := fresh.Finish(context.Background(), id, chatagent.ToolCallSucceeded, nil, ""); err != nil {
			t.Fatalf("finish tool call: %v", err)
		}
		events := sink.snapshot()
		if len(events) != 2 {
			t.Fatalf("expected running and finished events, got %+v", events)
		}
		if call, ok := events[1].Payload.(persistence.ToolCall); !ok || call.Name != "agentflow.chat" || call.Status != persistence.ToolCallStatusSucceeded {
			t.Fatalf("expected reloaded persisted call, got %+v", events[1].Payload)
		}
	})

	t.Run("should return the start and finish errors when tool-call persistence is unavailable", func(t *testing.T) {
		_, sessions := newTestSessions(t, projects)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		replaceSessionRepo(t, sessions, "tools", closedToolCallRepo(t))
		rec := newSessionToolCallRecorder(sessions, &recordingEvents{}, sess.ID, "message-1")
		if _, err := rec.Start(context.Background(), "agentflow.chat", nil); err == nil {
			t.Fatal("expected start error")
		}
		if err := rec.Finish(context.Background(), "tool-1", chatagent.ToolCallSucceeded, nil, ""); err == nil {
			t.Fatal("expected finish error")
		}
	})

	t.Run("should return the configuration error when the recorder is nil but still be safe to call", func(t *testing.T) {
		var rec *sessionToolCallRecorder
		if _, err := rec.Start(context.Background(), "agentflow.chat", nil); err == nil {
			t.Fatal("expected start error")
		}
		if err := rec.Finish(context.Background(), "tool-1", chatagent.ToolCallSucceeded, nil, ""); err == nil {
			t.Fatal("expected finish error")
		}
	})
}
