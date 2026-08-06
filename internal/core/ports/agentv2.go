package ports

import (
	"context"
	"time"
)

type AgentSession struct {
	ID        string         `json:"id"`
	Provider  string         `json:"provider,omitempty"`
	Token     string         `json:"token,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at,omitempty"`
	UpdatedAt time.Time      `json:"updated_at,omitempty"`
}

type AgentV2Event struct {
	Time       time.Time      `json:"time"`
	Kind       string         `json:"kind"`
	SessionID  string         `json:"session_id,omitempty"`
	Provider   string         `json:"provider,omitempty"`
	RunID      string         `json:"run_id,omitempty"`
	NodeID     string         `json:"node_id,omitempty"`
	InstanceID string         `json:"instance_id,omitempty"`
	Attempt    int            `json:"attempt,omitempty"`
	Retry      int            `json:"retry,omitempty"`
	Text       string         `json:"text,omitempty"`
	Message    string         `json:"message,omitempty"`
	Retryable  bool           `json:"retryable,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type AgentV2Sink interface {
	Emit(context.Context, AgentV2Event) error
}

type AgentV2Request struct {
	AgentRequest
	ContinuePrompt   string
	Session          *AgentSession
	MaxRetries       int
	RetryableMatches []string
}

type AgentV2Result struct {
	AgentResult
	Session *AgentSession
}

type AgentV2Provider interface {
	RunV2(context.Context, AgentV2Request, AgentV2Sink) (AgentV2Result, error)
}

type AgentV2SessionResumer interface {
	CanResumeV2() bool
}

type AgentV2ProviderRegistry interface {
	GetV2(name string) (AgentV2Provider, bool)
}

type StaticAgentV2ProviderRegistry struct {
	providers map[string]AgentV2Provider
}

func NewStaticAgentV2ProviderRegistry(providers map[string]AgentV2Provider) *StaticAgentV2ProviderRegistry {
	copied := make(map[string]AgentV2Provider, len(providers))
	for name, provider := range providers {
		copied[name] = provider
	}
	return &StaticAgentV2ProviderRegistry{providers: copied}
}

func (r *StaticAgentV2ProviderRegistry) GetV2(name string) (AgentV2Provider, bool) {
	provider, ok := r.providers[name]
	return provider, ok
}
