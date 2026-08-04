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
