package fake

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func (p *Provider) RunV2(ctx context.Context, req agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	if sink == nil {
		sink = agentv2.NoopSink{}
	}

	session := agentv2.NewSession(req.Provider)
	if req.Session != nil {
		session = *req.Session
		if session.Provider == "" {
			session.Provider = req.Provider
		}
	}
	session.Provider = req.Provider
	if session.Metadata == nil {
		session.Metadata = map[string]any{}
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		prompt = fmt.Sprintf("fake response for %s", req.NodeID)
	}

	_ = sink.Emit(ctx, agentv2.Event{
		Time:       time.Now().UTC(),
		Kind:       agentv2.KindSessionStarted,
		SessionID:  session.ID,
		Provider:   req.Provider,
		RunID:      req.RunID,
		NodeID:     req.NodeID,
		InstanceID: req.InstanceID,
		Attempt:    req.Attempt,
		Metadata:   map[string]any{},
	})
	_ = sink.Emit(ctx, agentv2.Event{
		Time:       time.Now().UTC(),
		Kind:       agentv2.KindTurnStarted,
		SessionID:  session.ID,
		Provider:   req.Provider,
		RunID:      req.RunID,
		NodeID:     req.NodeID,
		InstanceID: req.InstanceID,
		Attempt:    req.Attempt,
		Text:       prompt,
	})
	_ = sink.Emit(ctx, agentv2.Event{
		Time:       time.Now().UTC(),
		Kind:       agentv2.KindTurnDelta,
		SessionID:  session.ID,
		Provider:   req.Provider,
		RunID:      req.RunID,
		NodeID:     req.NodeID,
		InstanceID: req.InstanceID,
		Attempt:    req.Attempt,
		Text:       prompt,
	})
	_ = sink.Emit(ctx, agentv2.Event{
		Time:       time.Now().UTC(),
		Kind:       agentv2.KindTurnCompleted,
		SessionID:  session.ID,
		Provider:   req.Provider,
		RunID:      req.RunID,
		NodeID:     req.NodeID,
		InstanceID: req.InstanceID,
		Attempt:    req.Attempt,
		Text:       prompt,
	})

	session.Token = session.ID
	session.Metadata["session_id"] = session.Token

	return agentv2.Result{
		Text:     prompt,
		Metadata: map[string]any{"session_id": session.Token},
		Session:  &session,
	}, nil
}

var _ agentv2.Provider = (*Provider)(nil)
var _ ports.AgentProviderWithHandle = (*Provider)(nil)
var _ ports.AgentProviderWithHealth = (*Provider)(nil)
