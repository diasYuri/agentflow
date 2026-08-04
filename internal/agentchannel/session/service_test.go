package session_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

type stubProjects struct {
	byName map[string]app.Project
}

func newStubProjects(projects ...app.Project) *stubProjects {
	out := &stubProjects{byName: make(map[string]app.Project)}
	for _, project := range projects {
		out.byName[project.Name] = project
	}
	return out
}

func (s *stubProjects) Resolve(name string) (app.Project, error) {
	if p, ok := s.byName[name]; ok {
		return p, nil
	}
	return app.Project{}, fmt.Errorf("project %q not found", name)
}

func (s *stubProjects) List() ([]app.Project, error) {
	out := make([]app.Project, 0, len(s.byName))
	for _, p := range s.byName {
		out = append(out, p)
	}
	return out, nil
}

func openSessions(t *testing.T, projects session.ProjectResolver) *session.Sessions {
	t.Helper()
	dir := t.TempDir()
	db, err := persistence.Open(context.Background(), filepath.Join(dir, "web.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	svc, err := session.NewSessions(session.Options{DB: db, Projects: projects})
	if err != nil {
		t.Fatalf("new sessions: %v", err)
	}
	return svc
}

func TestCreateSessionSnapshotsProjectRoot(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/projects/demo"})
	svc := openSessions(t, projects)
	created, err := svc.Create(context.Background(), session.CreateInput{ProjectName: "demo", Title: "first"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ProjectPath != "/projects/demo" {
		t.Fatalf("expected snapshot of project path, got %q", created.ProjectPath)
	}
	// Mutate the registry to confirm the snapshot does not drift.
	projects.byName["demo"] = app.Project{Name: "demo", Path: "/projects/demo-renamed"}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectPath != "/projects/demo" {
		t.Fatalf("snapshot drifted: %q", got.ProjectPath)
	}
}

func TestResolveOrCreateByExternalKeyReusesChannelSession(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/projects/demo"})
	svc := openSessions(t, projects)
	input := session.CreateInput{
		ProjectName:         "demo",
		Title:               "slack thread",
		Source:              "slack",
		ExternalKey:         "slack:T1:C1:1700000000.000100",
		ExternalWorkspaceID: "T1",
		ExternalChannelID:   "C1",
		ExternalThreadID:    "1700000000.000100",
		ExternalUserID:      "U1",
		ActorID:             "actor-1",
		ActorKind:           "user",
	}
	first, err := svc.ResolveOrCreateByExternalKey(context.Background(), input)
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	second, err := svc.ResolveOrCreateByExternalKey(context.Background(), input)
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected session reuse, first=%s second=%s", first.ID, second.ID)
	}
	if second.Source != "slack" || second.ExternalWorkspaceID != "T1" || second.ExternalChannelID != "C1" || second.ActorID != "actor-1" || second.ActorKind != "user" {
		t.Fatalf("external identity was not persisted: %+v", second)
	}
}

func TestResolveOrCreateByExternalKeyAllowsPendingProject(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/projects/demo"})
	svc := openSessions(t, projects)
	created, err := svc.ResolveOrCreateByExternalKey(context.Background(), session.CreateInput{
		Title:       "slack thread",
		Source:      "slack",
		ExternalKey: "slack:T1:C1:1700000000.000100",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	if created.ProjectName != "" || created.ProjectPath != "" {
		t.Fatalf("expected pending project, got %+v", created)
	}
}

func TestCreateRejectsMissingProjectWithoutExternalKey(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/projects/demo"})
	svc := openSessions(t, projects)
	_, err := svc.Create(context.Background(), session.CreateInput{Title: "web"})
	if err == nil || !strings.Contains(err.Error(), "project is required") {
		t.Fatalf("expected project requirement, got %v", err)
	}
}

func TestBindProjectSnapshotsProjectRoot(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/projects/demo"})
	svc := openSessions(t, projects)
	created, err := svc.ResolveOrCreateByExternalKey(context.Background(), session.CreateInput{
		Source:      "slack",
		ExternalKey: "slack:T1:C1:thread",
	})
	if err != nil {
		t.Fatalf("create pending: %v", err)
	}
	bound, err := svc.BindProject(context.Background(), created.ID, "demo")
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if bound.ProjectName != "demo" || bound.ProjectPath != "/projects/demo" {
		t.Fatalf("unexpected bound session: %+v", bound)
	}
	projects.byName["demo"] = app.Project{Name: "demo", Path: "/projects/renamed"}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ProjectPath != "/projects/demo" {
		t.Fatalf("snapshot drifted: %q", got.ProjectPath)
	}
}

func TestBindProjectRejectsSwitch(t *testing.T) {
	projects := newStubProjects(
		app.Project{Name: "demo", Path: "/p"},
		app.Project{Name: "other", Path: "/other"},
	)
	svc := openSessions(t, projects)
	created, err := svc.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = svc.BindProject(context.Background(), created.ID, "other")
	if !errors.Is(err, session.ErrProjectSwitch) {
		t.Fatalf("expected ErrProjectSwitch, got %v", err)
	}
}

func TestAssertProjectMatchesBlocksSwitch(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/p"})
	svc := openSessions(t, projects)
	created, err := svc.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.AssertProjectMatches(context.Background(), created.ID, "demo"); err != nil {
		t.Fatalf("matching project should succeed: %v", err)
	}
	_, err = svc.AssertProjectMatches(context.Background(), created.ID, "other")
	if !errors.Is(err, session.ErrProjectSwitch) {
		t.Fatalf("expected ErrProjectSwitch, got %v", err)
	}
}

func TestAppendMessageOffloadsLargePayloads(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/p"})
	svc := openSessions(t, projects)
	created, err := svc.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	small, err := svc.AppendMessage(context.Background(), created.ID, session.AppendInput{
		Role:    persistence.MessageRoleUser,
		Content: "hello",
	})
	if err != nil {
		t.Fatalf("append small: %v", err)
	}
	if small.PayloadRef != "" || small.Content != "hello" {
		t.Fatalf("small message should inline: %+v", small)
	}
	large := strings.Repeat("x", persistence.MaxInlineMessageBytes+100)
	big, err := svc.AppendMessage(context.Background(), created.ID, session.AppendInput{
		Role:    persistence.MessageRoleAssistant,
		Content: large,
	})
	if err != nil {
		t.Fatalf("append big: %v", err)
	}
	if big.PayloadRef == "" || big.Content != "" {
		t.Fatalf("large message should offload: %+v", big)
	}
	body, _, err := svc.ResolvePayload(context.Background(), big.PayloadRef)
	if err != nil {
		t.Fatalf("resolve payload: %v", err)
	}
	if string(body) != large {
		t.Fatalf("payload content mismatch")
	}
}

func TestAppendMessageRejectsEmptyContent(t *testing.T) {
	projects := newStubProjects(app.Project{Name: "demo", Path: "/p"})
	svc := openSessions(t, projects)
	created, _ := svc.Create(context.Background(), session.CreateInput{ProjectName: "demo"})
	_, err := svc.AppendMessage(context.Background(), created.ID, session.AppendInput{Role: persistence.MessageRoleUser, Content: " \t"})
	if !errors.Is(err, session.ErrEmptyContent) {
		t.Fatalf("expected ErrEmptyContent, got %v", err)
	}
}
