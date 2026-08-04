package channel

import (
	"context"
	"errors"
	"fmt"
	"strings"

	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const (
	ActionObjectiveCreate  = "objective.create"
	ActionObjectiveApprove = "objective.approve"
	ActionObjectivePlan    = "objective.plan"
	ActionObjectivePause   = "objective.pause"
	ActionObjectiveCancel  = "objective.cancel"
	ActionObjectiveRead    = "objective.read"
	ActionMappingAdmin     = "channel_mapping.admin"
)

var ErrUnauthorized = errors.New("channel command is not authorized")

type CommandContext struct {
	Channel             string                `json:"channel"`
	ExternalWorkspaceID string                `json:"external_workspace_id,omitempty"`
	ExternalUserID      string                `json:"external_user_id,omitempty"`
	Scope               coreworkspace.Context `json:"scope"`
	CorrelationID       string                `json:"correlation_id,omitempty"`
}

type Gateway struct {
	mappings ports.ChannelIdentityMappingRepository
	maestro  *appmaestro.Service
}

func NewGateway(mappings ports.ChannelIdentityMappingRepository, maestro *appmaestro.Service) (*Gateway, error) {
	if mappings == nil || maestro == nil {
		return nil, fmt.Errorf("channel mappings and maestro service are required")
	}
	return &Gateway{mappings: mappings, maestro: maestro}, nil
}

func (g *Gateway) CreateMapping(ctx context.Context, value corechannel.IdentityMapping) error {
	if err := value.Validate(); err != nil {
		return err
	}
	return g.mappings.CreateChannelIdentityMapping(ctx, value)
}

func (g *Gateway) ListMappings(ctx context.Context, channel string) ([]corechannel.IdentityMapping, error) {
	return g.mappings.ListChannelIdentityMappings(ctx, channel)
}

func (g *Gateway) RevokeMapping(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("mapping id is required")
	}
	return g.mappings.RevokeChannelIdentityMapping(ctx, id)
}

func (g *Gateway) ResolveMapping(ctx context.Context, channel, externalWorkspaceID, externalUserID string) (corechannel.IdentityMapping, error) {
	value, err := g.mappings.ResolveChannelIdentityMapping(ctx, channel, externalWorkspaceID, externalUserID)
	if err != nil {
		return corechannel.IdentityMapping{}, ErrUnauthorized
	}
	return value, nil
}

func (g *Gateway) CreateObjective(ctx context.Context, command CommandContext, intent string, policy coremaestro.PolicyContext) (coremaestro.Objective, error) {
	actor, scope, err := g.authorize(ctx, command, ActionObjectiveCreate)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	return g.maestro.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Scope: scope, Actor: actor, Intent: intent, Policy: policy, CorrelationID: command.CorrelationID})
}

func (g *Gateway) ApproveObjective(ctx context.Context, command CommandContext, id string) (coremaestro.Objective, error) {
	actor, scope, err := g.authorize(ctx, command, ActionObjectiveApprove)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	return g.maestro.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{Scope: scope, ObjectiveID: id, Actor: actor, CorrelationID: command.CorrelationID})
}

func (g *Gateway) PlanObjective(ctx context.Context, command CommandContext, id string) (coremaestro.Plan, error) {
	actor, scope, err := g.authorize(ctx, command, ActionObjectivePlan)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	return g.maestro.PlanObjective(ctx, appmaestro.PlanObjectiveInput{Scope: scope, ObjectiveID: id, Actor: actor, CorrelationID: command.CorrelationID})
}

func (g *Gateway) PauseObjective(ctx context.Context, command CommandContext, id string) (coremaestro.Objective, error) {
	actor, scope, err := g.authorize(ctx, command, ActionObjectivePause)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	return g.maestro.PauseObjective(ctx, appmaestro.ObjectiveActionInput{Scope: scope, ObjectiveID: id, Actor: actor, CorrelationID: command.CorrelationID})
}

func (g *Gateway) CancelObjective(ctx context.Context, command CommandContext, id string) (coremaestro.Objective, error) {
	actor, scope, err := g.authorize(ctx, command, ActionObjectiveCancel)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	return g.maestro.CancelObjective(ctx, appmaestro.ObjectiveActionInput{Scope: scope, ObjectiveID: id, Actor: actor, CorrelationID: command.CorrelationID})
}

func (g *Gateway) GetObjective(ctx context.Context, command CommandContext, id string) (coremaestro.Objective, error) {
	_, scope, err := g.authorize(ctx, command, ActionObjectiveRead)
	if err != nil {
		return coremaestro.Objective{}, err
	}
	return g.maestro.GetObjective(ctx, scope, id)
}

func (g *Gateway) ListObjectives(ctx context.Context, command CommandContext, cursor string, limit int) ([]coremaestro.Objective, string, error) {
	_, scope, err := g.authorize(ctx, command, ActionObjectiveRead)
	if err != nil {
		return nil, "", err
	}
	return g.maestro.ListObjectives(ctx, scope, cursor, limit)
}

func (g *Gateway) GetPlan(ctx context.Context, command CommandContext, id string) (coremaestro.Plan, error) {
	_, scope, err := g.authorize(ctx, command, ActionObjectiveRead)
	if err != nil {
		return coremaestro.Plan{}, err
	}
	return g.maestro.GetPlan(ctx, scope, id)
}

func (g *Gateway) authorize(ctx context.Context, command CommandContext, action string) (coremaestro.Actor, coreworkspace.Context, error) {
	scope := command.Scope.Normalize()
	if err := scope.Validate(); err != nil {
		return coremaestro.Actor{}, coreworkspace.Context{}, err
	}
	if strings.TrimSpace(command.Channel) == "local" {
		return coremaestro.Actor{ID: "agentflow-local", Kind: coremaestro.ActorUser, DisplayName: "Local user"}, scope, nil
	}
	mapping, err := g.mappings.ResolveChannelIdentityMapping(ctx, command.Channel, command.ExternalWorkspaceID, command.ExternalUserID)
	if err != nil {
		return coremaestro.Actor{}, coreworkspace.Context{}, ErrUnauthorized
	}
	if !mapping.Allows(scope, action) {
		return coremaestro.Actor{}, coreworkspace.Context{}, ErrUnauthorized
	}
	return mapping.Actor, scope, nil
}
