package agentchannel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/agentchannel/diagnostics"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

func TestShould_configure_defaults_and_timeout_helpers_when_options_are_partial(t *testing.T) {
	t.Run("should reject missing sessions when constructing a service", func(t *testing.T) {
		svc, err := NewService(Options{})
		if err == nil || !strings.Contains(err.Error(), "Sessions is required") {
			t.Fatalf("expected sessions requirement, got svc=%v err=%v", svc, err)
		}
	})

	t.Run("should default logger and schedule registry when omitted", func(t *testing.T) {
		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{}})
		svc, err := NewService(Options{Sessions: sessions})
		if err != nil {
			t.Fatalf("new service: %v", err)
		}
		if svc.logger == nil {
			t.Fatal("expected default logger")
		}
		if svc.Schedules == nil {
			t.Fatal("expected default schedule registry")
		}
		_ = db
	})

	t.Run("should use defaults when timeout and history limits are not configured", func(t *testing.T) {
		var nilSvc *Service
		if got := nilSvc.chatAgentTimeout(); got != defaultChatAgentTimeout {
			t.Fatalf("unexpected timeout: %v", got)
		}
		if got := nilSvc.chatAgentHistoryLimit(); got != defaultChatAgentHistoryLen {
			t.Fatalf("unexpected history limit: %d", got)
		}

		svc := &Service{ChatAgentTimeout: 5 * time.Second, ChatAgentHistoryLimit: 9}
		if got := svc.chatAgentTimeout(); got != 5*time.Second {
			t.Fatalf("unexpected timeout: %v", got)
		}
		if got := svc.chatAgentHistoryLimit(); got != 9 {
			t.Fatalf("unexpected history limit: %d", got)
		}
	})
}

func TestShould_handle_project_selection_and_message_resolution_helpers(t *testing.T) {
	t.Run("should reject project listing when resolver is missing", func(t *testing.T) {
		var nilSvc *Service
		if _, err := nilSvc.listProjects(); err == nil {
			t.Fatal("expected error when service is nil")
		}

		svc := &Service{}
		if _, err := svc.listProjects(); err == nil || !strings.Contains(err.Error(), "Projects is required") {
			t.Fatalf("expected project resolver error, got %v", err)
		}
	})

	t.Run("should sort and filter project choices before prompting", func(t *testing.T) {
		svc := &Service{Projects: projectResolverStub{projects: map[string]app.Project{
			"zulu":    {Name: "zulu"},
			"alpha":   {Name: "alpha"},
			"blank":   {Name: "  "},
			"bravo":   {Name: "bravo"},
			"ignored": {},
		}}}
		choices, err := svc.listProjects()
		if err != nil {
			t.Fatalf("list projects: %v", err)
		}
		if len(choices) != 3 || choices[0].Name != "alpha" || choices[1].Name != "bravo" || choices[2].Name != "zulu" {
			t.Fatalf("unexpected choices: %+v", choices)
		}
		if got := projectNames(choices); got != "alpha, bravo, zulu" {
			t.Fatalf("unexpected prompt names: %q", got)
		}
	})

	t.Run("should match projects by exact or case-insensitive name", func(t *testing.T) {
		projects := []projectChoice{{Name: "demo"}, {Name: "App"}}
		if got, ok := selectProject(projects, "demo"); !ok || got.Name != "demo" {
			t.Fatalf("expected exact match, got %+v ok=%v", got, ok)
		}
		if got, ok := selectProject(projects, "app"); !ok || got.Name != "App" {
			t.Fatalf("expected case-insensitive match, got %+v ok=%v", got, ok)
		}
		if got, ok := selectProject(projects, "missing"); ok || got.Name != "" {
			t.Fatalf("expected no match, got %+v ok=%v", got, ok)
		}
	})

	t.Run("should resolve inline content payloads and history ordering", func(t *testing.T) {
		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{"demo": {Name: "demo", Path: "/demo"}}})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}

		inline, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: "hello",
		})
		if err != nil {
			t.Fatalf("append inline: %v", err)
		}
		if _, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleAssistant,
			Content: strings.Repeat("x", persistence.MaxInlineMessageBytes+1),
		}); err != nil {
			t.Fatalf("append large: %v", err)
		}
		if _, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleAssistant,
			Content: "older",
		}); err != nil {
			t.Fatalf("append older: %v", err)
		}
		current, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: "latest",
		})
		if err != nil {
			t.Fatalf("append current: %v", err)
		}

		svc := &Service{Sessions: sessions, ChatAgentHistoryLimit: 2}
		history, err := svc.loadChatHistory(context.Background(), sess.ID, current.ID)
		if err != nil {
			t.Fatalf("load history: %v", err)
		}
		if len(history) != 2 {
			t.Fatalf("unexpected history length: %d", len(history))
		}
		if history[0].Content != strings.Repeat("x", persistence.MaxInlineMessageBytes+1) || history[1].Content != "older" {
			t.Fatalf("unexpected history: %+v", history)
		}

		if got, err := svc.resolveMessageText(context.Background(), inline); err != nil || got != "hello" {
			t.Fatalf("resolve inline message: %q err=%v", got, err)
		}
		if got, err := svc.resolveMessageText(context.Background(), persistence.Message{}); err != nil || got != "" {
			t.Fatalf("resolve empty message: %q err=%v", got, err)
		}
		_ = db
	})

	t.Run("should surface payload and history errors when repositories fail", func(t *testing.T) {
		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{"demo": {Name: "demo", Path: "/demo"}}})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		svc := &Service{Sessions: sessions}

		replaceSessionRepo(t, sessions, "payloads", closedPayloadStore(t))
		if _, err := svc.resolveMessageText(context.Background(), persistence.Message{PayloadRef: "payload"}); err == nil || !strings.Contains(err.Error(), "resolve payload") {
			t.Fatalf("expected payload resolution error, got %v", err)
		}

		replaceSessionRepo(t, sessions, "messages", closedMessageRepo(t))
		if _, err := svc.loadChatHistory(context.Background(), sess.ID, ""); err == nil {
			t.Fatal("expected history load error")
		}
		_ = db
	})

	t.Run("should stop loading history when a payload cannot be resolved", func(t *testing.T) {
		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{"demo": {Name: "demo", Path: "/demo"}}})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		if _, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: strings.Repeat("x", persistence.MaxInlineMessageBytes+1),
		}); err != nil {
			t.Fatalf("append payload message: %v", err)
		}
		replaceSessionRepo(t, sessions, "payloads", closedPayloadStore(t))
		svc := &Service{Sessions: sessions}
		if _, err := svc.loadChatHistory(context.Background(), sess.ID, ""); err == nil {
			t.Fatal("expected payload resolution error")
		}
		_ = db
	})
}

func TestShould_handle_metadata_and_scheduling_helpers_when_inputs_are_sparse(t *testing.T) {
	t.Run("should return empty metadata values when keys are missing or not strings", func(t *testing.T) {
		if got := metadataString(nil, "provider"); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}
		if got := metadataString(map[string]any{"provider": 123}, "provider"); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}
		if got := metadataString(map[string]any{"provider": "openai"}, "provider"); got != "openai" {
			t.Fatalf("expected string value, got %q", got)
		}
	})

	t.Run("should ignore scheduling when the service is nil, the agent is missing, or the message is not from a user", func(t *testing.T) {
		var nilSvc *Service
		nilSvc.ScheduleUserMessage("s1", persistence.Message{Role: persistence.MessageRoleUser})

		(&Service{}).ScheduleUserMessage("s1", persistence.Message{Role: persistence.MessageRoleUser})
		(&Service{ChatAgent: &stubAgent{}}).ScheduleUserMessage("s1", persistence.Message{Role: persistence.MessageRoleAssistant})
	})
}

func TestShould_publish_messages_log_events_and_record_failures_when_dependencies_are_present(t *testing.T) {
	t.Run("should publish messages only when an event sink is configured", func(t *testing.T) {
		var nilSvc *Service
		nilSvc.PublishMessage(persistence.Message{SessionID: "s1"})

		sink := &recordingEvents{}
		svc := &Service{Events: sink}
		msg := persistence.Message{SessionID: "s1", CorrelationID: "corr-1"}
		svc.PublishMessage(msg)
		events := sink.snapshot()
		if len(events) != 1 || events[0].SessionID != "s1" || events[0].CorrelationID != "corr-1" {
			t.Fatalf("unexpected published events: %+v", events)
		}
	})

	t.Run("should record failures only when diagnostics are configured and the error is non-nil", func(t *testing.T) {
		var nilSvc *Service
		nilSvc.recordChatAgentFailure(context.Background(), "s1", "corr-1", errors.New("boom"))

		svc := &Service{}
		svc.recordChatAgentFailure(context.Background(), "s1", "corr-1", errors.New("boom"))
		svc.recordChatAgentFailure(context.Background(), "s1", "corr-1", nil)

		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{}})
		recorder, err := diagnostics.NewRecorder(diagnostics.Options{DB: db, Policy: diagnostics.DefaultPolicy()})
		if err != nil {
			t.Fatalf("new recorder: %v", err)
		}
		svc = &Service{Sessions: sessions, Diagnostics: recorder}
		svc.recordChatAgentFailure(context.Background(), "s1", "corr-1", errors.New("boom"))
		diags, err := recorder.ListBySession(context.Background(), "s1", 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 || diags[0].Source != "chat_agent" || diags[0].Code != "chat_agent_failed" || diags[0].CorrelationID != "corr-1" {
			t.Fatalf("unexpected diagnostics: %+v", diags)
		}
	})

	t.Run("should log chat agent lifecycle messages when a logger is configured", func(t *testing.T) {
		logger, buf := captureLogger()
		svc := &Service{logger: logger}
		svc.logChatAgentStart("s1", "m1", persistence.Session{ProjectName: "demo", Provider: "openai", Model: "gpt"})
		svc.logChatAgentComplete("s1", "m1", "a1", map[string]any{"provider": "openai", "model": "gpt"})
		svc.logChatAgentError("stage", "s1", "m1", errors.New("boom"))
		out := buf.String()
		for _, want := range []string{"chat agent started", "chat agent completed", "chat agent failed", "provider=openai", "model=gpt", "stage=stage"} {
			if !strings.Contains(out, want) {
				t.Fatalf("log output %q missing %q", out, want)
			}
		}

		var nilSvc *Service
		nilSvc.logChatAgentStart("s1", "m1", persistence.Session{})
		nilSvc.logChatAgentComplete("s1", "m1", "a1", nil)
		nilSvc.logChatAgentError("stage", "s1", "m1", nil)

		(&Service{}).logChatAgentStart("s1", "m1", persistence.Session{})
		(&Service{}).logChatAgentComplete("s1", "m1", "a1", nil)
		(&Service{}).logChatAgentError("stage", "s1", "m1", errors.New("boom"))
	})
}
