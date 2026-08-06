package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func TestV2MappingResolveEndpoint(t *testing.T) {
	svc, mux, _ := newTestService(t)
	svc.ChannelV2 = &channelV2Stub{mapping: corechannel.IdentityMapping{ID: "slack-user", Channel: "slack", ExternalWorkspaceID: "T1", ExternalUserID: "U1"}}
	rec := doReq(t, mux, http.MethodGet, "/api/v2/channel/mappings/resolve?channel=slack&external_workspace_id=T1&external_user_id=U1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestV2MappingResolvePreservesDaemonStatus(t *testing.T) {
	svc, mux, _ := newTestService(t)
	svc.ChannelV2 = &channelV2Stub{err: &daemon.HTTPStatusError{StatusCode: http.StatusNotFound, Message: "mapping not found"}}
	rec := doReq(t, mux, http.MethodGet, "/api/v2/channel/mappings/resolve?channel=slack&external_workspace_id=T1&external_user_id=U1", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

type channelV2Stub struct {
	mapping corechannel.IdentityMapping
	err     error
}

func (s *channelV2Stub) CreateObjectiveV2(context.Context, daemon.CreateObjectiveV2Request) (coremaestro.Objective, error) {
	return coremaestro.Objective{}, nil
}

func (s *channelV2Stub) ListObjectivesV2(context.Context, daemon.ChannelCommand, string, int) ([]coremaestro.Objective, string, error) {
	return nil, "", nil
}

func (s *channelV2Stub) GetObjectiveV2(context.Context, daemon.ChannelCommand, string) (coremaestro.Objective, error) {
	return coremaestro.Objective{}, nil
}

func (s *channelV2Stub) ObjectiveActionV2(context.Context, daemon.ChannelCommand, string, string) (coremaestro.Objective, error) {
	return coremaestro.Objective{}, nil
}

func (s *channelV2Stub) GetPlanV2(context.Context, daemon.ChannelCommand, string) (coremaestro.Plan, error) {
	return coremaestro.Plan{}, nil
}

func (s *channelV2Stub) CreateChannelMappingV2(_ context.Context, mapping corechannel.IdentityMapping) (corechannel.IdentityMapping, error) {
	return mapping, nil
}

func (s *channelV2Stub) ListChannelMappingsV2(context.Context, string) ([]corechannel.IdentityMapping, error) {
	return nil, nil
}

func (s *channelV2Stub) ResolveChannelMappingV2(_ context.Context, channel, externalWorkspaceID, externalUserID string) (corechannel.IdentityMapping, error) {
	if s.err != nil {
		return corechannel.IdentityMapping{}, s.err
	}
	if channel != s.mapping.Channel || externalWorkspaceID != s.mapping.ExternalWorkspaceID || externalUserID != s.mapping.ExternalUserID {
		return corechannel.IdentityMapping{}, errors.New("mapping not found")
	}
	return s.mapping, nil
}

func (s *channelV2Stub) RevokeChannelMappingV2(context.Context, string) error {
	return nil
}
