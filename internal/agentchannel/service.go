// Package agentchannel coordinates channel-neutral conversations with the
// AgentFlow assistant. Delivery adapters such as web or Slack translate their
// transport-specific requests into this package and keep channel details out of
// the core flow.
package agentchannel

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/diasYuri/agentflow/internal/agentchannel/chatagent"
	"github.com/diasYuri/agentflow/internal/agentchannel/diagnostics"
	"github.com/diasYuri/agentflow/internal/agentchannel/events"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
	"github.com/diasYuri/agentflow/internal/app"
)

const (
	defaultChatAgentTimeout    = 60 * time.Second
	defaultChatAgentHistoryLen = 40
	ChannelRetention           = 90 * 24 * time.Hour
)

// ChatAgent is the narrow interface the channel service uses to produce
// assistant responses. Nil means chat is not configured.
type ChatAgent interface {
	Run(ctx context.Context, req chatagent.RunRequest) (chatagent.RunResponse, error)
}

// EventSink receives channel-neutral conversation events. Web adapts this to
// SSE; other channels can map the same events to their own delivery mechanism.
type EventSink interface {
	Publish(sessionID string, kind events.Kind, payload any, correlationID string) events.Event
}

// Options bundles dependencies for Service.
type Options struct {
	Sessions              *session.Sessions
	Projects              session.ProjectResolver
	Schedules             chatagent.ScheduleRegistry
	Diagnostics           *diagnostics.Recorder
	Events                EventSink
	WorkflowDefinitions   chatagent.WorkflowDefinitionClient
	WorkflowRuns          chatagent.WorkflowRunClient
	ChatAgent             ChatAgent
	ChatAgentTimeout      time.Duration
	ChatAgentHistoryLimit int
	Logger                *slog.Logger
}

// Service owns the channel-neutral message-to-agent orchestration.
type Service struct {
	Sessions              *session.Sessions
	Projects              session.ProjectResolver
	Schedules             chatagent.ScheduleRegistry
	Diagnostics           *diagnostics.Recorder
	Events                EventSink
	WorkflowDefinitions   chatagent.WorkflowDefinitionClient
	WorkflowRuns          chatagent.WorkflowRunClient
	ChatAgent             ChatAgent
	ChatAgentTimeout      time.Duration
	ChatAgentHistoryLimit int
	logger                *slog.Logger
}

// ConversationInput identifies a channel-neutral conversation. Channel
// adapters own the meaning of the external fields and pass only opaque values
// into this layer.
type ConversationInput struct {
	WorkspaceID         string
	ActorID             string
	ActorKind           string
	ProjectName         string
	Title               string
	Provider            string
	Model               string
	Source              string
	ExternalKey         string
	ExternalWorkspaceID string
	ExternalChannelID   string
	ExternalThreadID    string
	ExternalUserID      string
	Metadata            map[string]any
}

// UserMessageInput is the command adapters use to send a user turn into the
// shared agent channel.
type UserMessageInput struct {
	SessionID     string
	Conversation  ConversationInput
	Content       string
	CorrelationID string
	Metadata      map[string]any
	Async         bool
}

// UserMessageResult is the durable result of accepting a user message.
type UserMessageResult struct {
	Session persistence.Session
	Message persistence.Message
}

// NewService wires a channel-neutral service.
func NewService(opts Options) (*Service, error) {
	if opts.Sessions == nil {
		return nil, errors.New("agentchannel: Sessions is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Schedules == nil {
		opts.Schedules = app.NewScheduleRegistry(nil)
	}
	return &Service{
		Sessions:              opts.Sessions,
		Projects:              opts.Projects,
		Schedules:             opts.Schedules,
		Diagnostics:           opts.Diagnostics,
		Events:                opts.Events,
		WorkflowDefinitions:   opts.WorkflowDefinitions,
		WorkflowRuns:          opts.WorkflowRuns,
		ChatAgent:             opts.ChatAgent,
		ChatAgentTimeout:      opts.ChatAgentTimeout,
		ChatAgentHistoryLimit: opts.ChatAgentHistoryLimit,
		logger:                opts.Logger,
	}, nil
}
