package agentv2adapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

type Adapter struct {
	provider agentv2.Provider
	sessions agentv2.SessionStore
}

func New(provider agentv2.Provider, sessions agentv2.SessionStore) (*Adapter, error) {
	if provider == nil {
		return nil, fmt.Errorf("agentv2 provider is required")
	}
	if sessions == nil {
		sessions = agentv2.NewMemorySessionStore()
	}
	return &Adapter{provider: provider, sessions: sessions}, nil
}

func (a *Adapter) RunTurn(ctx context.Context, input ports.ProviderTurnRequest) (ports.ProviderTurnResult, error) {
	if strings.TrimSpace(input.Provider) == "" {
		return ports.ProviderTurnResult{}, fmt.Errorf("provider is required")
	}
	var session *agentv2.Session
	if strings.TrimSpace(input.NativeSessionID) != "" {
		stored, ok := a.sessions.Get(input.NativeSessionID)
		if !ok {
			return ports.ProviderTurnResult{}, ports.ErrProviderSessionInvalid
		}
		session = stored
	}
	var events []coremaestro.TurnEvent
	result, err := a.provider.RunV2(ctx, agentv2.Request{Provider: input.Provider, Model: input.Model, Prompt: input.Prompt, Metadata: input.Metadata, Session: session}, eventSink(func(_ context.Context, event agentv2.Event) error {
		occurredAt := event.Time
		if occurredAt.IsZero() {
			occurredAt = time.Now().UTC()
		}
		events = append(events, coremaestro.TurnEvent{Kind: string(event.Kind), OccurredAt: occurredAt, Retryable: event.Retryable})
		return nil
	}))
	if err != nil {
		return ports.ProviderTurnResult{}, err
	}
	if result.Session == nil || strings.TrimSpace(result.Session.ID) == "" {
		return ports.ProviderTurnResult{}, fmt.Errorf("agentv2 provider returned no session")
	}
	a.sessions.Save(*result.Session)
	return ports.ProviderTurnResult{Text: result.Text, NativeSessionID: result.Session.ID, Events: events}, nil
}

type eventSink func(context.Context, agentv2.Event) error

func (f eventSink) Emit(ctx context.Context, event agentv2.Event) error { return f(ctx, event) }

var _ ports.ProviderTurnAdapter = (*Adapter)(nil)
