package agentchannel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/diasYuri/agentflow/internal/agentchannel/chatagent"
	"github.com/diasYuri/agentflow/internal/agentchannel/diagnostics"
	"github.com/diasYuri/agentflow/internal/agentchannel/events"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

type projectResolverStub struct {
	projects map[string]app.Project
	listErr  error
}

func (s projectResolverStub) Resolve(name string) (app.Project, error) {
	if p, ok := s.projects[name]; ok {
		return p, nil
	}
	return app.Project{}, fmt.Errorf("project %q not found", name)
}

func (s projectResolverStub) List() ([]app.Project, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]app.Project, 0, len(s.projects))
	for _, project := range s.projects {
		out = append(out, project)
	}
	return out, nil
}

type recordingEvents struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *recordingEvents) Publish(sessionID string, kind events.Kind, payload any, correlationID string) events.Event {
	ev := events.Event{
		SessionID:     sessionID,
		Kind:          kind,
		CorrelationID: correlationID,
		Payload:       payload,
	}
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
	return ev
}

func (r *recordingEvents) snapshot() []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]events.Event, len(r.events))
	copy(out, r.events)
	return out
}

type stubAgent struct {
	resp     chatagent.RunResponse
	err      error
	afterRun func()

	mu   sync.Mutex
	runs int
	req  chatagent.RunRequest
}

func (a *stubAgent) Run(_ context.Context, req chatagent.RunRequest) (chatagent.RunResponse, error) {
	a.mu.Lock()
	a.runs++
	a.req = req
	afterRun := a.afterRun
	a.mu.Unlock()
	if afterRun != nil {
		afterRun()
	}
	return a.resp, a.err
}

func (a *stubAgent) runCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.runs
}

func (a *stubAgent) request() chatagent.RunRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.req
}

func newTestDB(t *testing.T) *persistence.DB {
	t.Helper()
	db, err := persistence.Open(context.Background(), filepathForTempDB(t))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func filepathForTempDB(t *testing.T) string {
	t.Helper()
	return t.TempDir() + "/agentchannel.sqlite"
}

func newTestSessions(t *testing.T, projects session.ProjectResolver) (*persistence.DB, *session.Sessions) {
	t.Helper()
	if projects == nil {
		projects = projectResolverStub{projects: map[string]app.Project{}}
	}
	db := newTestDB(t)
	sessions, err := session.NewSessions(session.Options{DB: db, Projects: projects})
	if err != nil {
		t.Fatalf("new sessions: %v", err)
	}
	return db, sessions
}

func newTestService(t *testing.T, projects session.ProjectResolver, agent ChatAgent) (*persistence.DB, *session.Sessions, *Service, *recordingEvents, *diagnostics.Recorder) {
	t.Helper()
	db, sessions := newTestSessions(t, projects)
	recorder, err := diagnostics.NewRecorder(diagnostics.Options{DB: db, Policy: diagnostics.DefaultPolicy()})
	if err != nil {
		t.Fatalf("new recorder: %v", err)
	}
	eventsSink := &recordingEvents{}
	svc, err := NewService(Options{
		Sessions:    sessions,
		Projects:    projects,
		Diagnostics: recorder,
		Events:      eventsSink,
		ChatAgent:   agent,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return db, sessions, svc, eventsSink, recorder
}

func replaceSessionRepo(t *testing.T, sessions *session.Sessions, field string, value any) {
	t.Helper()
	target := reflect.ValueOf(sessions).Elem().FieldByName(field)
	if !target.IsValid() {
		t.Fatalf("missing session field %q", field)
	}
	reflect.NewAt(target.Type(), unsafe.Pointer(target.UnsafeAddr())).Elem().Set(reflect.ValueOf(value))
}

func closedMessageRepo(t *testing.T) *persistence.MessageRepository {
	t.Helper()
	db := newTestDB(t)
	repo := persistence.NewMessageRepository(db)
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	return repo
}

func closedToolCallRepo(t *testing.T) *persistence.ToolCallRepository {
	t.Helper()
	db := newTestDB(t)
	repo := persistence.NewToolCallRepository(db)
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	return repo
}

func closedPayloadStore(t *testing.T) *persistence.PayloadStore {
	t.Helper()
	db := newTestDB(t)
	repo := persistence.NewPayloadStore(db)
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	return repo
}

func waitForMessages(t *testing.T, sessions *session.Sessions, sessionID string, want int) []persistence.Message {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		messages, err := sessions.ListMessages(context.Background(), sessionID, 0)
		if err == nil && len(messages) == want {
			return messages
		}
		time.Sleep(10 * time.Millisecond)
	}
	messages, err := sessions.ListMessages(context.Background(), sessionID, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	t.Fatalf("expected %d messages, got %d", want, len(messages))
	return nil
}

func captureLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}
