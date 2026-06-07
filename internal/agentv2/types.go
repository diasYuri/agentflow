package agentv2

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

type Kind string

const (
	KindSessionStarted  Kind = "session.started"
	KindSessionResumed  Kind = "session.resumed"
	KindTurnStarted     Kind = "turn.started"
	KindTurnDelta       Kind = "turn.delta"
	KindTurnTool        Kind = "turn.tool"
	KindTurnCompleted   Kind = "turn.completed"
	KindTurnFailed      Kind = "turn.failed"
	KindTurnRetrying    Kind = "turn.retrying"
	KindProviderWarning Kind = "provider.warning"
	KindProviderError   Kind = "provider.error"
)

type Event struct {
	Time       time.Time      `json:"time"`
	Kind       Kind           `json:"kind"`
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
	Raw        any            `json:"raw,omitempty"`
}

type Sink interface {
	Emit(ctx context.Context, event Event) error
}

type NoopSink struct{}

func (NoopSink) Emit(context.Context, Event) error { return nil }

type Session struct {
	ID        string         `json:"id"`
	Provider  string         `json:"provider,omitempty"`
	Token     string         `json:"token,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at,omitempty"`
	UpdatedAt time.Time      `json:"updated_at,omitempty"`
}

type Request struct {
	RunID            string
	NodeID           string
	InstanceID       string
	Attempt          int
	Provider         string
	Model            string
	System           string
	Prompt           string
	ContinuePrompt   string
	WorkingDir       string
	Env              map[string]string
	OutputSchema     map[string]any
	Metadata         map[string]any
	Sandbox          workflow.SandboxSpec
	Session          *Session
	MaxRetries       int
	RetryableMatches []string
}

type Result struct {
	Text      string         `json:"text,omitempty"`
	JSON      any            `json:"json,omitempty"`
	RawEvents []Event        `json:"raw_events,omitempty"`
	Usage     *ports.Usage   `json:"usage,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Session   *Session       `json:"session,omitempty"`
}

type Provider interface {
	RunV2(ctx context.Context, req Request, sink Sink) (Result, error)
}
