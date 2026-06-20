package goal

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/agentv2"
)

// TestGeneratorOnAttemptFiresRunningOk asserts the happy-path
// "running" → "ok" sequence for a single attempt.
func TestGeneratorOnAttemptFiresRunningOk(t *testing.T) {
	sess := agentv2.NewSession("scripted")
	p := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`, Session: &sess},
	)
	g := &Generator{Provider: p, MaxRetries: 3}

	type call struct {
		attempt    int
		status     string
		errMsg     string
	}
	var calls []call
	g.OnAttempt = func(attempt int, status, errMsg string) {
		calls = append(calls, call{attempt, status, errMsg})
	}

	spec, attempts, err := g.Generate(context.Background(), `{"title":"x"}`)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if spec == nil || attempts != 1 {
		t.Fatalf("got spec=%v attempts=%d, want non-nil + 1", spec, attempts)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d OnAttempt calls, want 2: %+v", len(calls), calls)
	}
	if calls[0] != (call{1, "running", ""}) {
		t.Errorf("calls[0] = %+v, want {1 running \"\"}", calls[0])
	}
	if calls[1] != (call{1, "ok", ""}) {
		t.Errorf("calls[1] = %+v, want {1 ok \"\"}", calls[1])
	}
}

// TestGeneratorOnAttemptFiresErrorOk asserts the retry sequence:
// first attempt fails validation, second attempt succeeds. The
// callback should record running/error/running/ok.
func TestGeneratorOnAttemptFiresErrorOk(t *testing.T) {
	sess := agentv2.NewSession("scripted")
	p := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash"}]}`, Session: &sess},
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash","command":"echo fixed"}]}`, Session: &sess},
	)
	v := &Validator{}
	g := &Generator{Provider: p, Validator: v, MaxRetries: 3}

	type call struct {
		attempt int
		status  string
		errMsg  string
	}
	var calls []call
	g.OnAttempt = func(attempt int, status, errMsg string) {
		calls = append(calls, call{attempt, status, errMsg})
	}

	if _, _, err := g.Generate(context.Background(), `{}`); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	want := []call{
		{1, "running", ""},
		{1, "error", ""},
		{2, "running", ""},
		{2, "ok", ""},
	}
	if len(calls) != len(want) {
		t.Fatalf("got %d OnAttempt calls, want %d: %+v", len(calls), len(want), calls)
	}
	for i, w := range want {
		if calls[i].attempt != w.attempt || calls[i].status != w.status {
			t.Errorf("calls[%d] = %+v, want %+v", i, calls[i], w)
		}
	}
	// The error call should carry a non-empty validator report.
	if calls[1].errMsg == "" {
		t.Errorf("calls[1].errMsg = empty, want validator report")
	}
}

// TestGeneratorOnAttemptNilIsNoop asserts that a nil OnAttempt
// is safe and produces the same result.
func TestGeneratorOnAttemptNilIsNoop(t *testing.T) {
	sess := agentv2.NewSession("scripted")
	p := newSequencedProvider(nil,
		agentv2.Result{Text: `{"name":"x","nodes":[{"id":"a","kind":"bash","command":"echo hi"}]}`, Session: &sess},
	)
	g := &Generator{Provider: p, MaxRetries: 3}
	if _, _, err := g.Generate(context.Background(), `{}`); err != nil {
		t.Fatalf("Generate with nil OnAttempt: %v", err)
	}
}
