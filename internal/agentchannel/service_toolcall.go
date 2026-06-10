package agentchannel

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/diasYuri/agentflow/internal/agentchannel/chatagent"
	"github.com/diasYuri/agentflow/internal/agentchannel/diagnostics"
	"github.com/diasYuri/agentflow/internal/agentchannel/events"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
)

type sessionToolCallRecorder struct {
	sessions   *session.Sessions
	events     EventSink
	sessionID  string
	messageID  string
	mu         sync.Mutex
	activeCall map[string]persistence.ToolCall
}

func newSessionToolCallRecorder(sessions *session.Sessions, events EventSink, sessionID, messageID string) *sessionToolCallRecorder {
	return &sessionToolCallRecorder{
		sessions:   sessions,
		events:     events,
		sessionID:  sessionID,
		messageID:  messageID,
		activeCall: map[string]persistence.ToolCall{},
	}
}

func (r *sessionToolCallRecorder) Start(ctx context.Context, name string, request any) (string, error) {
	if r == nil || r.sessions == nil {
		return "", errors.New("tool call recorder is not configured")
	}
	call := persistence.ToolCall{
		SessionID:     r.sessionID,
		MessageID:     r.messageID,
		Name:          name,
		Status:        persistence.ToolCallStatusRunning,
		CorrelationID: diagnostics.NewCorrelationID(),
	}
	stored, err := r.sessions.RecordToolCall(ctx, call)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.activeCall[stored.ID] = stored
	r.mu.Unlock()
	r.publish(stored)
	return stored.ID, nil
}

func (r *sessionToolCallRecorder) Finish(ctx context.Context, id string, status chatagent.ToolCallStatus, response any, errMsg string) error {
	if r == nil || r.sessions == nil {
		return errors.New("tool call recorder is not configured")
	}
	persistedStatus := persistence.ToolCallStatus(status)
	if err := r.sessions.UpdateToolCallStatus(ctx, id, persistedStatus, "", errMsg); err != nil {
		return err
	}
	call := persistence.ToolCall{ID: id, SessionID: r.sessionID, MessageID: r.messageID, Status: persistedStatus, Error: errMsg, FinishedAt: time.Now().UTC()}
	r.mu.Lock()
	if existing, ok := r.activeCall[id]; ok {
		call = existing
		call.Status = persistedStatus
		call.Error = errMsg
		call.FinishedAt = time.Now().UTC()
		delete(r.activeCall, id)
	}
	r.mu.Unlock()
	if call.Name == "" {
		if stored, err := r.sessions.GetToolCall(ctx, id); err == nil {
			call = stored
			call.Status = persistedStatus
			call.Error = errMsg
			call.FinishedAt = time.Now().UTC()
		}
	}
	r.publish(call)
	return nil
}

func (r *sessionToolCallRecorder) publish(call persistence.ToolCall) {
	if r != nil && r.events != nil {
		r.events.Publish(r.sessionID, events.KindToolCall, call, call.CorrelationID)
	}
}
