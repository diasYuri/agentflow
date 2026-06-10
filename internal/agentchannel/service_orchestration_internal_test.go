package agentchannel

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentchannel/chatagent"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

func TestShould_submit_user_message_in_sync_and_async_modes_when_session_exists(t *testing.T) {
	projects := projectResolverStub{projects: map[string]app.Project{
		"demo": {Name: "demo", Path: "/demo"},
	}}

	t.Run("should dispatch synchronously when async is false", func(t *testing.T) {
		agent := &stubAgent{resp: chatagent.RunResponse{
			Text:     "assistant reply",
			Metadata: map[string]any{"provider": "openai", "model": "gpt-4"},
		}}
		_, sessions, svc, eventsSink, _ := newTestService(t, projects, agent)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo", Title: "thread"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}

		result, err := svc.SubmitUserMessage(context.Background(), UserMessageInput{
			SessionID:     sess.ID,
			Content:       "hello",
			CorrelationID: "corr-1",
			Metadata:      map[string]any{"topic": "sync"},
		})
		if err != nil {
			t.Fatalf("submit: %v", err)
		}
		if result.Session.ID != sess.ID || result.Session.ProjectName != "demo" || result.Message.Content != "hello" {
			t.Fatalf("unexpected result: %+v", result)
		}
		if agent.runCount() != 1 {
			t.Fatalf("expected one agent run, got %d", agent.runCount())
		}
		req := agent.request()
		if req.SessionID != sess.ID || req.ProjectName != "demo" || req.ProjectPath != "/demo" || req.UserMessage != "hello" {
			t.Fatalf("unexpected agent request: %+v", req)
		}
		if req.HistoryLimit != defaultChatAgentHistoryLen || req.ToolEnvironment == nil || req.ToolEnvironment.Recorder == nil {
			t.Fatalf("agent request missing orchestration dependencies: %+v", req)
		}
		messages := waitForMessages(t, sessions, sess.ID, 2)
		if messages[0].Role != persistence.MessageRoleUser || messages[1].Role != persistence.MessageRoleAssistant || messages[1].Content != "assistant reply" {
			t.Fatalf("unexpected stored messages: %+v", messages)
		}
		events := eventsSink.snapshot()
		if len(events) != 4 {
			t.Fatalf("expected message and tool-call events, got %+v", events)
		}
	})

	t.Run("should dispatch in background when async is true", func(t *testing.T) {
		agent := &stubAgent{resp: chatagent.RunResponse{Text: "async reply"}}
		_, sessions, svc, _, _ := newTestService(t, projects, agent)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}

		result, err := svc.SubmitUserMessage(context.Background(), UserMessageInput{
			SessionID: sess.ID,
			Content:   "hello async",
			Async:     true,
		})
		if err != nil {
			t.Fatalf("submit: %v", err)
		}
		if result.Session.ID != sess.ID {
			t.Fatalf("unexpected session: %+v", result.Session)
		}
		messages := waitForMessages(t, sessions, sess.ID, 2)
		if messages[1].Content != "async reply" {
			t.Fatalf("unexpected async reply: %+v", messages)
		}
		if agent.runCount() != 1 {
			t.Fatalf("expected one async agent run, got %d", agent.runCount())
		}
	})
}

func TestShould_return_errors_when_submitting_messages_with_bad_inputs_or_persistence_failures(t *testing.T) {
	projects := projectResolverStub{projects: map[string]app.Project{
		"demo": {Name: "demo", Path: "/demo"},
	}}

	t.Run("should return the session lookup error when an explicit session id is missing", func(t *testing.T) {
		_, _, svc, _, _ := newTestService(t, projects, &stubAgent{})
		_, err := svc.SubmitUserMessage(context.Background(), UserMessageInput{
			SessionID: "missing",
			Content:   "hello",
		})
		if err == nil {
			t.Fatal("expected session lookup error")
		}
	})

	t.Run("should return the resolve-conversation error when no project can be established", func(t *testing.T) {
		_, _, svc, _, _ := newTestService(t, projectResolverStub{projects: map[string]app.Project{}}, &stubAgent{})
		_, err := svc.SubmitUserMessage(context.Background(), UserMessageInput{
			Conversation: ConversationInput{Source: "slack", ExternalKey: ""},
			Content:      "hello",
		})
		if err == nil || !strings.Contains(err.Error(), "project is required") {
			t.Fatalf("expected project requirement error, got %v", err)
		}
	})

	t.Run("should return the append-message error when the user turn cannot be persisted", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projects, &stubAgent{})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		replaceSessionRepo(t, sessions, "messages", closedMessageRepo(t))
		_, err = svc.SubmitUserMessage(context.Background(), UserMessageInput{
			SessionID: sess.ID,
			Content:   "hello",
		})
		if err == nil {
			t.Fatal("expected append error")
		}
	})

	t.Run("should return the project-listing error when a pending conversation cannot offer choices", func(t *testing.T) {
		_, _, svc, _, _ := newTestService(t, projectResolverStub{listErr: errors.New("list boom")}, &stubAgent{})
		_, err := svc.SubmitUserMessage(context.Background(), UserMessageInput{
			Conversation: ConversationInput{
				Source:      "slack",
				ExternalKey: "slack:T1:C1:thread",
			},
			Content: "hello",
		})
		if err == nil || !strings.Contains(err.Error(), "list boom") {
			t.Fatalf("expected list error, got %v", err)
		}
	})
}

func TestShould_handle_pending_project_selection_errors_when_project_is_unbound(t *testing.T) {
	t.Run("should return the project-listing error when selection cannot be offered", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projectResolverStub{listErr: errors.New("list boom")}, &stubAgent{})
		sess, err := sessions.ResolveOrCreateByExternalKey(context.Background(), session.CreateInput{
			Source:      "slack",
			ExternalKey: "slack:T1:C1:thread",
		})
		if err != nil {
			t.Fatalf("create pending session: %v", err)
		}
		_, err = svc.handlePendingProjectSelection(context.Background(), sess, persistence.Message{CorrelationID: "corr-1"}, "demo")
		if err == nil || !strings.Contains(err.Error(), "list boom") {
			t.Fatalf("expected project list error, got %v", err)
		}
	})

	t.Run("should return the append-message error when the assistant prompt cannot be stored", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projectResolverStub{projects: map[string]app.Project{}}, &stubAgent{})
		sess, err := sessions.ResolveOrCreateByExternalKey(context.Background(), session.CreateInput{
			Source:      "slack",
			ExternalKey: "slack:T1:C1:thread",
		})
		if err != nil {
			t.Fatalf("create pending session: %v", err)
		}
		replaceSessionRepo(t, sessions, "messages", closedMessageRepo(t))
		_, err = svc.handlePendingProjectSelection(context.Background(), sess, persistence.Message{CorrelationID: "corr-1"}, "demo")
		if err == nil {
			t.Fatal("expected assistant append error")
		}
	})

	t.Run("should return the bind-project error when the selected project is unknown to the session registry", func(t *testing.T) {
		db, sessions := newTestSessions(t, projectResolverStub{projects: map[string]app.Project{}})
		ghostSvc := &Service{
			Sessions: sessions,
			Projects: projectResolverStub{projects: map[string]app.Project{
				"ghost": {Name: "ghost", Path: "/ghost"},
			}},
		}
		sess, err := sessions.ResolveOrCreateByExternalKey(context.Background(), session.CreateInput{
			Source:      "slack",
			ExternalKey: "slack:T1:C1:thread",
		})
		if err != nil {
			t.Fatalf("create pending session: %v", err)
		}
		_, err = ghostSvc.handlePendingProjectSelection(context.Background(), sess, persistence.Message{CorrelationID: "corr-1"}, "ghost")
		if err == nil || !strings.Contains(err.Error(), "resolve project") {
			t.Fatalf("expected bind-project error, got %v", err)
		}
		_ = db
	})
}

func TestShould_handle_user_message_failure_paths_when_collaborators_break(t *testing.T) {
	projects := projectResolverStub{projects: map[string]app.Project{
		"demo": {Name: "demo", Path: "/demo"},
	}}

	t.Run("should return the session load error when the session is missing", func(t *testing.T) {
		_, _, svc, _, _ := newTestService(t, projects, &stubAgent{})
		svc.HandleUserMessage(context.Background(), "missing", persistence.Message{ID: "m1", CorrelationID: "corr-1"})
		diags, err := svc.Diagnostics.ListBySession(context.Background(), "missing", 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when tool-call recording cannot start", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projects, &stubAgent{})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		replaceSessionRepo(t, sessions, "tools", closedToolCallRepo(t))
		svc.HandleUserMessage(context.Background(), sess.ID, persistence.Message{ID: "m1", CorrelationID: "corr-1", Content: "hello"})
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when payload text cannot be resolved", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projects, &stubAgent{})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		replaceSessionRepo(t, sessions, "payloads", closedPayloadStore(t))
		svc.HandleUserMessage(context.Background(), sess.ID, persistence.Message{
			ID:         "m1",
			SessionID:  sess.ID,
			Content:    "",
			PayloadRef: "payload-ref",
		})
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when chat history cannot be loaded", func(t *testing.T) {
		_, sessions, svc, _, _ := newTestService(t, projects, &stubAgent{})
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		replaceSessionRepo(t, sessions, "messages", closedMessageRepo(t))
		svc.HandleUserMessage(context.Background(), sess.ID, persistence.Message{ID: "m1", SessionID: sess.ID, Content: "hello"})
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when the chat agent returns an error", func(t *testing.T) {
		agent := &stubAgent{err: errors.New("chat failed")}
		_, sessions, svc, _, _ := newTestService(t, projects, agent)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		current, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: "hello",
		})
		if err != nil {
			t.Fatalf("append user message: %v", err)
		}
		svc.HandleUserMessage(context.Background(), sess.ID, current)
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when assistant reply persistence fails", func(t *testing.T) {
		var sessions *session.Sessions
		closedMessages := closedMessageRepo(t)
		agent := &stubAgent{
			resp: chatagent.RunResponse{Text: "assistant reply"},
			afterRun: func() {
				replaceSessionRepo(t, sessions, "messages", closedMessages)
			},
		}
		_, sessions, svc, _, _ := newTestService(t, projects, agent)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		current, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: "hello",
		})
		if err != nil {
			t.Fatalf("append user message: %v", err)
		}
		svc.HandleUserMessage(context.Background(), sess.ID, current)
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})

	t.Run("should stop when tool-call finalization fails after a successful reply", func(t *testing.T) {
		var sessions *session.Sessions
		closedTools := closedToolCallRepo(t)
		agent := &stubAgent{
			resp: chatagent.RunResponse{Text: "assistant reply"},
			afterRun: func() {
				replaceSessionRepo(t, sessions, "tools", closedTools)
			},
		}
		_, sessions, svc, _, _ := newTestService(t, projects, agent)
		sess, err := sessions.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		current, err := sessions.AppendMessage(context.Background(), sess.ID, session.AppendInput{
			Role:    persistence.MessageRoleUser,
			Content: "hello",
		})
		if err != nil {
			t.Fatalf("append user message: %v", err)
		}
		svc.HandleUserMessage(context.Background(), sess.ID, current)
		diags, err := svc.Diagnostics.ListBySession(context.Background(), sess.ID, 0)
		if err != nil {
			t.Fatalf("list diagnostics: %v", err)
		}
		if len(diags) != 1 {
			t.Fatalf("expected one diagnostic, got %+v", diags)
		}
	})
}
