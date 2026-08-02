package agentv2adapter_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/adapters/agent/fake"
	agentv2adapter "github.com/diasYuri/agentflow/internal/adapters/maestro/agentv2"
	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

type eventCostProvider struct{}

func (eventCostProvider) RunV2(ctx context.Context, _ agentv2.Request, sink agentv2.Sink) (agentv2.Result, error) {
	if err := sink.Emit(ctx, agentv2.Event{Kind: agentv2.KindTurnCompleted, Time: time.Now(), Metadata: map[string]any{"cost_usd": 0.0125}}); err != nil {
		return agentv2.Result{}, err
	}
	return agentv2.Result{Session: &agentv2.Session{ID: "native"}, Metadata: map[string]any{}}, nil
}

func TestAdapterKeepsNativeSessionPrivateWhileResuming(t *testing.T) {
	adapter, err := agentv2adapter.New(fake.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := adapter.RunTurn(context.Background(), ports.ProviderTurnRequest{Provider: "fake", Prompt: "first"})
	if err != nil || first.NativeSessionID == "" || len(first.Events) == 0 {
		t.Fatalf("first = %#v, err = %v", first, err)
	}
	if first.Events[0].Kind == "" {
		t.Fatalf("event was not normalized: %#v", first.Events[0])
	}
	second, err := adapter.RunTurn(context.Background(), ports.ProviderTurnRequest{Provider: "fake", NativeSessionID: first.NativeSessionID, Prompt: "second"})
	if err != nil || second.NativeSessionID != first.NativeSessionID {
		t.Fatalf("second = %#v, err = %v", second, err)
	}
}

func TestAdapterReportsUnknownNativeSessionForLogicalRotation(t *testing.T) {
	adapter, err := agentv2adapter.New(fake.New(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = adapter.RunTurn(context.Background(), ports.ProviderTurnRequest{Provider: "fake", NativeSessionID: "missing", Prompt: "resume"})
	if !errors.Is(err, ports.ErrProviderSessionInvalid) {
		t.Fatalf("error = %v", err)
	}
}

func TestAdapterPreservesCostReportedByCompletedEvent(t *testing.T) {
	adapter, err := agentv2adapter.New(eventCostProvider{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := adapter.RunTurn(context.Background(), ports.ProviderTurnRequest{Provider: "claude", Prompt: "cost"})
	if err != nil || result.CostUSD != 0.0125 {
		t.Fatalf("result = %#v, err = %v", result, err)
	}
}
