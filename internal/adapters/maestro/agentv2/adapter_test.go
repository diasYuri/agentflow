package agentv2adapter_test

import (
	"context"
	"errors"
	"testing"

	"github.com/diasYuri/agentflow/internal/adapters/agent/fake"
	agentv2adapter "github.com/diasYuri/agentflow/internal/adapters/maestro/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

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
