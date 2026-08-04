package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ChannelCommand struct {
	Channel             string `json:"channel"`
	ExternalWorkspaceID string `json:"external_workspace_id,omitempty"`
	ExternalUserID      string `json:"external_user_id,omitempty"`
	WorkspaceID         string `json:"workspace_id"`
	ProjectID           string `json:"project_id,omitempty"`
	ProjectName         string `json:"project_name,omitempty"`
	CorrelationID       string `json:"correlation_id,omitempty"`
}

func LocalChannelCommand(scope coreworkspace.Context) ChannelCommand {
	scope = scope.Normalize()
	return ChannelCommand{Channel: "local", WorkspaceID: string(scope.WorkspaceID), ProjectID: string(scope.ProjectID), ProjectName: scope.ProjectName}
}

type CreateObjectiveV2Request struct {
	ChannelCommand
	Intent string                    `json:"intent"`
	Policy coremaestro.PolicyContext `json:"policy,omitempty"`
}

func (c *Client) CreateObjectiveV2(ctx context.Context, input CreateObjectiveV2Request) (coremaestro.Objective, error) {
	var out coremaestro.Objective
	err := c.do(ctx, http.MethodPost, "/v2/objectives", input, &out)
	return out, err
}

func (c *Client) ListObjectivesV2(ctx context.Context, command ChannelCommand, cursor string, limit int) ([]coremaestro.Objective, string, error) {
	var out struct {
		Objectives []coremaestro.Objective `json:"objectives"`
		NextCursor string                  `json:"next_cursor"`
	}
	err := c.do(ctx, http.MethodGet, channelQueryPath("/v2/objectives", command, url.Values{"cursor": []string{cursor}, "limit": []string{strconvItoa(limit)}}), nil, &out)
	return out.Objectives, out.NextCursor, err
}

func (c *Client) GetObjectiveV2(ctx context.Context, command ChannelCommand, id string) (coremaestro.Objective, error) {
	var out coremaestro.Objective
	err := c.do(ctx, http.MethodGet, channelQueryPath("/v2/objectives/"+url.PathEscape(id), command, nil), nil, &out)
	return out, err
}

func (c *Client) ObjectiveActionV2(ctx context.Context, command ChannelCommand, id, action string) (coremaestro.Objective, error) {
	var out coremaestro.Objective
	err := c.do(ctx, http.MethodPost, channelQueryPath("/v2/objectives/"+url.PathEscape(id)+"/"+url.PathEscape(action), command, nil), nil, &out)
	return out, err
}

func (c *Client) GetPlanV2(ctx context.Context, command ChannelCommand, id string) (coremaestro.Plan, error) {
	var out coremaestro.Plan
	err := c.do(ctx, http.MethodGet, channelQueryPath("/v2/plans/"+url.PathEscape(id), command, nil), nil, &out)
	return out, err
}

func (c *Client) CreateChannelMappingV2(ctx context.Context, value corechannel.IdentityMapping) (corechannel.IdentityMapping, error) {
	var out corechannel.IdentityMapping
	err := c.do(ctx, http.MethodPost, "/v2/channel/mappings", value, &out)
	return out, err
}

func (c *Client) ListChannelMappingsV2(ctx context.Context, channel string) ([]corechannel.IdentityMapping, error) {
	var out struct {
		Mappings []corechannel.IdentityMapping `json:"mappings"`
	}
	path := "/v2/channel/mappings"
	if strings.TrimSpace(channel) != "" {
		path += "?channel=" + url.QueryEscape(channel)
	}
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out.Mappings, err
}

func (c *Client) RevokeChannelMappingV2(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v2/channel/mappings/"+url.PathEscape(id), nil, nil)
}

func (c *Client) ResolveChannelMappingV2(ctx context.Context, channel, externalWorkspaceID, externalUserID string) (corechannel.IdentityMapping, error) {
	var out corechannel.IdentityMapping
	values := url.Values{"channel": []string{channel}, "external_workspace_id": []string{externalWorkspaceID}, "external_user_id": []string{externalUserID}}
	err := c.do(ctx, http.MethodGet, "/v2/channel/mappings/resolve?"+values.Encode(), nil, &out)
	return out, err
}

func channelQueryPath(path string, command ChannelCommand, extra url.Values) string {
	values := url.Values{}
	values.Set("channel", command.Channel)
	values.Set("workspace_id", command.WorkspaceID)
	if command.ExternalWorkspaceID != "" {
		values.Set("external_workspace_id", command.ExternalWorkspaceID)
	}
	if command.ExternalUserID != "" {
		values.Set("external_user_id", command.ExternalUserID)
	}
	if command.ProjectID != "" {
		values.Set("project_id", command.ProjectID)
	}
	if command.ProjectName != "" {
		values.Set("project_name", command.ProjectName)
	}
	if command.CorrelationID != "" {
		values.Set("correlation_id", command.CorrelationID)
	}
	for key, valuesForKey := range extra {
		for _, value := range valuesForKey {
			if value != "" {
				values.Add(key, value)
			}
		}
	}
	return path + "?" + values.Encode()
}

func strconvItoa(value int) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", value)
}
