package bootstrap

import (
	"context"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

type agentV2ProviderBridge struct {
	provider agentv2.Provider
}

func newAgentV2ProviderRegistry(providers map[string]agentv2.Provider) ports.AgentV2ProviderRegistry {
	bridges := make(map[string]ports.AgentV2Provider, len(providers))
	for name, provider := range providers {
		bridges[name] = agentV2ProviderBridge{provider: provider}
	}
	return ports.NewStaticAgentV2ProviderRegistry(bridges)
}

func (b agentV2ProviderBridge) RunV2(ctx context.Context, req ports.AgentV2Request, sink ports.AgentV2Sink) (ports.AgentV2Result, error) {
	result, err := b.provider.RunV2(ctx, toAgentV2Request(req), agentV2SinkBridge{sink: sink})
	if err != nil {
		return ports.AgentV2Result{}, err
	}
	return ports.AgentV2Result{
		AgentResult: ports.AgentResult{Text: result.Text, JSON: result.JSON, Usage: result.Usage, Metadata: result.Metadata},
		Session:     fromAgentV2Session(result.Session),
	}, nil
}

func (b agentV2ProviderBridge) CanResumeV2() bool {
	provider, ok := b.provider.(interface{ CanResumeV2() bool })
	return ok && provider.CanResumeV2()
}

func toAgentV2Request(req ports.AgentV2Request) agentv2.Request {
	return agentv2.Request{
		RunID: req.RunID, NodeID: req.NodeID, InstanceID: req.InstanceID, Attempt: req.Attempt,
		Provider: req.Provider, Model: req.Model, System: req.System, Prompt: req.Prompt,
		ContinuePrompt: req.ContinuePrompt, WorkingDir: req.WorkingDir, Env: req.Env,
		OutputSchema: req.OutputSchema, Metadata: req.Metadata, Sandbox: req.Sandbox,
		Session: fromCoreSession(req.Session), MaxRetries: req.MaxRetries, RetryableMatches: req.RetryableMatches,
	}
}

func fromCoreSession(session *ports.AgentSession) *agentv2.Session {
	if session == nil {
		return nil
	}
	return &agentv2.Session{ID: session.ID, Provider: session.Provider, Token: session.Token, Metadata: session.Metadata, CreatedAt: session.CreatedAt, UpdatedAt: session.UpdatedAt}
}

func fromAgentV2Session(session *agentv2.Session) *ports.AgentSession {
	if session == nil {
		return nil
	}
	return &ports.AgentSession{ID: session.ID, Provider: session.Provider, Token: session.Token, Metadata: session.Metadata, CreatedAt: session.CreatedAt, UpdatedAt: session.UpdatedAt}
}

type agentV2SinkBridge struct {
	sink ports.AgentV2Sink
}

func (b agentV2SinkBridge) Emit(ctx context.Context, event agentv2.Event) error {
	if b.sink == nil {
		return nil
	}
	return b.sink.Emit(ctx, ports.AgentV2Event{
		Time: event.Time, Kind: string(event.Kind), SessionID: event.SessionID, Provider: event.Provider,
		RunID: event.RunID, NodeID: event.NodeID, InstanceID: event.InstanceID, Attempt: event.Attempt,
		Retry: event.Retry, Text: event.Text, Message: event.Message, Retryable: event.Retryable, Metadata: event.Metadata,
	})
}
