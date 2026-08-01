package agentchannel

import (
	"context"
	"fmt"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type ChannelSessions interface {
	Get(context.Context, string) (persistence.Session, error)
	ListMessages(context.Context, string, int) ([]persistence.Message, error)
	ResolvePayload(context.Context, string) ([]byte, persistence.PayloadDescriptor, error)
}

type HistoryFacade struct {
	sessions  ChannelSessions
	sessionID string
	limit     int
}

func NewHistoryFacade(sessions ChannelSessions, sessionID string, limit int) (*HistoryFacade, error) {
	if sessions == nil || strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("agentchannel sessions and session id are required")
	}
	if limit <= 0 {
		limit = 50
	}
	return &HistoryFacade{sessions: sessions, sessionID: strings.TrimSpace(sessionID), limit: limit}, nil
}

func (f *HistoryFacade) History(ctx context.Context, request ports.ContextRequest) ([]coremaestro.ContextItem, error) {
	channelSession, err := f.sessions.Get(ctx, f.sessionID)
	if err != nil {
		return nil, fmt.Errorf("load agentchannel session: %w", err)
	}
	if !matchesScope(request.Scope, channelSession) {
		return nil, nil
	}
	messages, err := f.sessions.ListMessages(ctx, f.sessionID, f.limit)
	if err != nil {
		return nil, fmt.Errorf("load agentchannel messages: %w", err)
	}
	items := make([]coremaestro.ContextItem, 0, len(messages))
	for _, message := range messages {
		content := message.Content
		if message.PayloadRef != "" {
			payload, _, err := f.sessions.ResolvePayload(ctx, message.PayloadRef)
			if err != nil {
				return nil, fmt.Errorf("resolve agentchannel message payload: %w", err)
			}
			content = string(payload)
		}
		if strings.TrimSpace(content) == "" {
			continue
		}
		items = append(items, coremaestro.ContextItem{
			Reference: "agentchannel:" + f.sessionID + ":message:" + message.ID,
			Scope:     request.Scope.Normalize(), Origin: coremaestro.ContextOriginHistory, Trust: coremaestro.ContextUntrusted,
			Inclusion: coremaestro.ContextPreferred, Priority: int(message.Sequence), Tokens: tokenEstimate(content), Content: content,
		})
	}
	return items, nil
}

func matchesScope(requested coreworkspace.Context, channel persistence.Session) bool {
	requested = requested.Normalize()
	workspaceID := strings.TrimSpace(channel.WorkspaceID)
	if workspaceID == "" {
		workspaceID = string(coreworkspace.DefaultWorkspaceID)
	}
	if workspaceID != string(requested.WorkspaceID) {
		return false
	}
	if requested.ProjectID != "" {
		return channel.ProjectID == string(requested.ProjectID)
	}
	return requested.ProjectName == "" || requested.ProjectName == channel.ProjectName
}

func tokenEstimate(value string) int {
	return (len([]rune(strings.TrimSpace(value))) + 3) / 4
}

var _ ports.ContextHistory = (*HistoryFacade)(nil)
