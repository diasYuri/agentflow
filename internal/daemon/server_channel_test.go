package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	channelsqlite "github.com/diasYuri/agentflow/internal/adapters/channel/sqlite"
	maestrogoal "github.com/diasYuri/agentflow/internal/adapters/maestro/goal"
	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	channelapp "github.com/diasYuri/agentflow/internal/app/channel"
	maestroapp "github.com/diasYuri/agentflow/internal/app/maestro"
	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/google/uuid"
)

func TestV2ObjectivesRequireMappedExternalIdentity(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/agentflow.sqlite"
	maestroStore, err := maestrosqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = maestroStore.Close() })
	service, err := maestroapp.NewService(maestroStore, maestrogoal.LegacyPlanner{}, nil, nil, uuid.NewString, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	mappingStore, err := channelsqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mappingStore.Close() })
	gateway, err := channelapp.NewGateway(mappingStore, service)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(Config{}, nil, time.Now(), func() {}, nil)
	server.SetChannelGateway(gateway)
	handler := server.routes()
	body := []byte(`{"channel":"slack","external_workspace_id":"T1","external_user_id":"U1","workspace_id":"default","intent":"ship it"}`)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v2/objectives", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	mapping := corechannel.IdentityMapping{ID: "slack-user", Channel: "slack", ExternalWorkspaceID: "T1", ExternalUserID: "U1", Actor: coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}, WorkspaceID: coreworkspace.DefaultWorkspaceID, Actions: []string{channelapp.ActionObjectiveCreate}}
	if err := gateway.CreateMapping(ctx, mapping); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v2/objectives", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var value coremaestro.Objective
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	if value.Actor.ID != "user-1" || value.Scope.WorkspaceID != coreworkspace.DefaultWorkspaceID {
		t.Fatalf("objective=%+v", value)
	}
}

func TestV2ChannelRoutesPaginateAndRespectMappingLifecycle(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/agentflow.sqlite"
	maestroStore, err := maestrosqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = maestroStore.Close() })
	service, err := maestroapp.NewService(maestroStore, maestrogoal.LegacyPlanner{}, nil, nil, uuid.NewString, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	mappingStore, err := channelsqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mappingStore.Close() })
	gateway, err := channelapp.NewGateway(mappingStore, service)
	if err != nil {
		t.Fatal(err)
	}
	mapping := corechannel.IdentityMapping{
		ID: "slack-user", Channel: "slack", ExternalWorkspaceID: "T1", ExternalUserID: "U1",
		Actor: coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}, WorkspaceID: coreworkspace.DefaultWorkspaceID,
		Actions: []string{channelapp.ActionObjectiveCreate, channelapp.ActionObjectiveRead, channelapp.ActionObjectiveApprove, channelapp.ActionObjectivePlan},
	}
	if err := gateway.CreateMapping(ctx, mapping); err != nil {
		t.Fatal(err)
	}
	server := NewServer(Config{}, nil, time.Now(), func() {}, nil)
	server.SetChannelGateway(gateway)
	handler := server.routes()
	create := func(intent string) coremaestro.Objective {
		t.Helper()
		body := []byte(`{"channel":"slack","external_workspace_id":"T1","external_user_id":"U1","workspace_id":"default","intent":"` + intent + `"}`)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v2/objectives", bytes.NewReader(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
		}
		var objective coremaestro.Objective
		if err := json.Unmarshal(rec.Body.Bytes(), &objective); err != nil {
			t.Fatal(err)
		}
		return objective
	}
	create("first")
	create("second")
	command := "channel=slack&external_workspace_id=T1&external_user_id=U1&workspace_id=default"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/objectives?"+command+"&limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var page struct {
		Objectives []coremaestro.Objective `json:"objectives"`
		NextCursor string                  `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Objectives) != 1 || page.NextCursor == "" {
		t.Fatalf("first page=%+v", page)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/objectives?"+command+"&limit=1&cursor="+page.NextCursor, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("second page status=%d body=%s", rec.Code, rec.Body.String())
	}
	var nextPage struct {
		Objectives []coremaestro.Objective `json:"objectives"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &nextPage); err != nil {
		t.Fatal(err)
	}
	if len(nextPage.Objectives) != 1 || nextPage.Objectives[0].ID == page.Objectives[0].ID {
		t.Fatalf("second page=%+v", nextPage)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/plans/missing?"+command, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing plan status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/channel/mappings/resolve?channel=slack&external_workspace_id=T1&external_user_id=U1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v2/channel/mappings/slack-user", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v2/channel/mappings/resolve?channel=slack&external_workspace_id=T1&external_user_id=U1", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("revoked resolve status=%d body=%s", rec.Code, rec.Body.String())
	}
}
