package handlers

import (
	"context"
	"errors"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// scriptedProvider returns a sequence of results driven by a
// closure. It implements both AgentProvider and
// AgentProviderWithHandle so the supervisor can use it directly.
type scriptedProvider struct {
	script func(call int) (coreports.AgentResult, coreports.ProviderHandle, error)
}

func (p *scriptedProvider) Run(ctx context.Context, req coreports.AgentRequest) (coreports.AgentResult, error) {
	res, _, err := p.RunWithHandle(ctx, req)
	return res, err
}

func (p *scriptedProvider) RunWithHandle(_ context.Context, _ coreports.AgentRequest) (coreports.AgentResult, coreports.ProviderHandle, error) {
	if p.script == nil {
		return coreports.AgentResult{}, noopHandle{}, nil
	}
	supervisorTestCall.Add(1)
	return p.script(int(supervisorTestCall.Get()))
}

var supervisorTestCall callCounter

type callCounter struct{ n int64 }

func (c *callCounter) Add(d int64) int64 {
	c.n += d
	return c.n
}

func (c *callCounter) Get() int64 { return c.n }

type scriptedHandle struct {
	pid   int
	death bool
}

func (h *scriptedHandle) PID() int             { return h.pid }
func (h *scriptedHandle) StartedAt() time.Time { return time.Time{} }
func (h *scriptedHandle) Alive() error {
	if h.death {
		return errDead
	}
	return nil
}

var errDead = errors.New("scripted: dead")

type noopHandle struct{}

func (noopHandle) PID() int             { return 0 }
func (noopHandle) Alive() error         { return nil }
func (noopHandle) StartedAt() time.Time { return time.Time{} }

func dyingResult(call int, max int) (coreports.AgentResult, coreports.ProviderHandle, error) {
	if call <= max {
		pe := coreports.NewProviderError(coreports.ProviderErrorProcessExited, "fake", errDead)
		return coreports.AgentResult{}, &scriptedHandle{pid: 1000 + call, death: true}, pe
	}
	return coreports.AgentResult{Text: "ok"}, &scriptedHandle{pid: 1000 + call, death: false}, nil
}

func TestSupervisorRestartsOnProcessDeath(t *testing.T) {
	supervisorTestCall = callCounter{}
	deaths := 0
	p := &scriptedProvider{script: func(call int) (coreports.AgentResult, coreports.ProviderHandle, error) {
		return dyingResult(call, 2) // first 2 die, third succeeds
	}}
	s := NewSupervisor(SupervisorConfig{
		NodeID:     "node-1",
		Provider:   "fake",
		Resilience: coreworkflow.ResilienceSpec{MaxProcessRestarts: 3, OnProcessDead: coreworkflow.ResilienceRestart, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 3600},
		Hooks: WatchdogHooks{OnProviderDeath: func(provider string) {
			if provider != "fake" {
				t.Fatalf("expected provider fake, got %q", provider)
			}
			deaths++
		}},
	})
	out := s.RunOnce(context.Background(), p, coreports.AgentRequest{NodeID: "node-1"})
	if out.Err != nil {
		t.Fatalf("expected success, got %v", out.Err)
	}
	if out.Result.Text != "ok" {
		t.Fatalf("expected text=ok, got %q", out.Result.Text)
	}
	if out.RestartCount < 2 {
		t.Fatalf("expected restart count >= 2, got %d", out.RestartCount)
	}
	if deaths != 2 {
		t.Fatalf("expected 2 provider deaths, got %d", deaths)
	}
}

func TestSupervisorFailsAfterMaxRestarts(t *testing.T) {
	supervisorTestCall = callCounter{}
	p := &scriptedProvider{script: func(call int) (coreports.AgentResult, coreports.ProviderHandle, error) {
		return dyingResult(call, 100) // always dies
	}}
	s := NewSupervisor(SupervisorConfig{
		NodeID:     "node-1",
		Provider:   "fake",
		Resilience: coreworkflow.ResilienceSpec{MaxProcessRestarts: 2, OnProcessDead: coreworkflow.ResilienceRestart, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 3600},
	})
	out := s.RunOnce(context.Background(), p, coreports.AgentRequest{NodeID: "node-1"})
	if out.Err == nil {
		t.Fatal("expected error after max restarts")
	}
	pe := coreports.AsProviderError(out.Err)
	if pe == nil || pe.Kind != coreports.ProviderErrorHung {
		t.Fatalf("expected Hung ProviderError, got %v", out.Err)
	}
}

func TestSupervisorPauseOnUnhealthy(t *testing.T) {
	supervisorTestCall = callCounter{}
	deaths := 0
	p := &scriptedProvider{script: func(call int) (coreports.AgentResult, coreports.ProviderHandle, error) {
		return dyingResult(call, 100) // every call dies
	}}
	s := NewSupervisor(SupervisorConfig{
		NodeID:     "node-1",
		Provider:   "fake",
		Resilience: coreworkflow.ResilienceSpec{MaxProcessRestarts: 0, OnProcessDead: coreworkflow.ResiliencePause, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 3600},
		Hooks: WatchdogHooks{OnProviderDeath: func(string) {
			deaths++
		}},
	})
	out := s.RunOnce(context.Background(), p, coreports.AgentRequest{NodeID: "node-1"})
	if !out.PauseRequested {
		t.Fatal("expected PauseRequested=true")
	}
	if deaths != 1 {
		t.Fatalf("expected 1 provider death, got %d", deaths)
	}
}

func TestSupervisorPauseOnLongRunning(t *testing.T) {
	p := &blockingLaunchedProvider{}
	s := NewSupervisor(SupervisorConfig{
		NodeID:           "node-1",
		Provider:         "fake",
		Resilience:       coreworkflow.ResilienceSpec{MaxProcessRestarts: 0, OnProcessDead: coreworkflow.ResilienceRestart, OnLongRunning: coreworkflow.ResiliencePause, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 1},
		Hooks:            WatchdogHooks{OnLongRunning: coreworkflow.ResiliencePause},
		LongRunningEvery: 10 * time.Millisecond,
	})
	out := s.RunOnce(context.Background(), p, coreports.AgentRequest{NodeID: "node-1"})
	if !out.PauseRequested {
		t.Fatal("expected PauseRequested=true")
	}
	if out.Err == nil {
		t.Fatal("expected pause outcome to carry an error")
	}
}

func TestSupervisorPropagatesUserCancel(t *testing.T) {
	p := &blockingProvider{}
	s := NewSupervisor(SupervisorConfig{
		NodeID:     "node-1",
		Provider:   "fake",
		Resilience: coreworkflow.ResilienceSpec{MaxProcessRestarts: 0, OnProcessDead: coreworkflow.ResilienceRestart, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 3600},
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	out := s.RunOnce(ctx, p, coreports.AgentRequest{NodeID: "node-1"})
	pe := coreports.AsProviderError(out.Err)
	if pe == nil || pe.Kind != coreports.ProviderErrorCancelled {
		t.Fatalf("expected Cancelled ProviderError, got %v", out.Err)
	}
}

type blockingProvider struct{}

func (p *blockingProvider) Run(ctx context.Context, _ coreports.AgentRequest) (coreports.AgentResult, error) {
	<-ctx.Done()
	return coreports.AgentResult{}, ctx.Err()
}
func (p *blockingProvider) RunWithHandle(ctx context.Context, req coreports.AgentRequest) (coreports.AgentResult, coreports.ProviderHandle, error) {
	res, err := p.Run(ctx, req)
	return res, noopHandle{}, err
}

type blockingLaunchedProvider struct{}

func (p *blockingLaunchedProvider) Run(ctx context.Context, _ coreports.AgentRequest) (coreports.AgentResult, error) {
	<-ctx.Done()
	return coreports.AgentResult{}, ctx.Err()
}

func (p *blockingLaunchedProvider) RunWithHandle(ctx context.Context, req coreports.AgentRequest) (coreports.AgentResult, coreports.ProviderHandle, error) {
	handle := &scriptedHandle{pid: 42}
	coreports.NotifyLaunch(ctx, handle)
	res, err := p.Run(ctx, req)
	return res, handle, err
}

func TestSupervisorRestartEmitsEvent(t *testing.T) {
	supervisorTestCall = callCounter{}
	emitter := &restartCaptureEmitter{}
	p := &scriptedProvider{script: func(call int) (coreports.AgentResult, coreports.ProviderHandle, error) {
		return dyingResult(call, 1) // first dies, second succeeds
	}}
	s := NewSupervisor(SupervisorConfig{
		NodeID:     "node-1",
		Provider:   "fake",
		Resilience: coreworkflow.ResilienceSpec{MaxProcessRestarts: 3, OnProcessDead: coreworkflow.ResilienceRestart, WatchdogIntervalSeconds: 5, SoftTimeoutSeconds: 3600},
		Hooks:      WatchdogHooks{Emitter: emitter},
	})
	out := s.RunOnce(context.Background(), p, coreports.AgentRequest{NodeID: "node-1"})
	if out.Err != nil {
		t.Fatalf("expected success, got %v", out.Err)
	}
	if emitter.restartCount == 0 {
		t.Fatal("expected at least one restart event")
	}
}

type restartCaptureEmitter struct {
	restartCount int
}

func (e *restartCaptureEmitter) emitState(_ context.Context, _ *ExecutionState, ev corerun.Event) error {
	if ev.Type == "agent.process_restart" {
		e.restartCount++
	}
	return nil
}
