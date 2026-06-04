package handlers

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// fakeProviderHandle reports Alive() based on a settable flag.
type fakeProviderHandle struct {
	pid        int
	startedAt  time.Time
	dead       atomic.Bool
	aliveCalls atomic.Int32
}

func (h *fakeProviderHandle) PID() int             { return h.pid }
func (h *fakeProviderHandle) StartedAt() time.Time { return h.startedAt }
func (h *fakeProviderHandle) Alive() error {
	h.aliveCalls.Add(1)
	if h.dead.Load() {
		return errHandleDead
	}
	return nil
}

var errHandleDead = watchdogTestErr("handle dead")

type watchdogTestErr string

func (e watchdogTestErr) Error() string { return string(e) }

type captureEmitter struct {
	mu     sync.Mutex
	events []corerun.Event
}

func (c *captureEmitter) emitState(_ context.Context, _ *ExecutionState, e corerun.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
	return nil
}

func (c *captureEmitter) snapshot() []corerun.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]corerun.Event, len(c.events))
	copy(out, c.events)
	return out
}

func findEvent(events []corerun.Event, eventType string) *corerun.Event {
	for i := range events {
		if events[i].Type == eventType {
			return &events[i]
		}
	}
	return nil
}

func TestWatchdogEmitsAgentDeadOnProcessDeath(t *testing.T) {
	handle := &fakeProviderHandle{pid: 1234, startedAt: time.Now()}
	emitter := &captureEmitter{}
	wd := NewWatchdog(handle, WatchdogConfig{
		Provider:  "fake",
		PollEvery: 10 * time.Millisecond,
		Hooks: WatchdogHooks{
			Emitter:       emitter,
			NodeID:        "node-1",
			OnProcessDead: coreworkflow.ResilienceRestart,
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	go wd.Run(ctx)
	time.Sleep(30 * time.Millisecond) // let one probe run while alive
	handle.dead.Store(true)
	select {
	case <-wd.Dead():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("watchdog did not detect process death")
	}
	cancel()
	wd.Stop()

	events := emitter.snapshot()
	dead := findEvent(events, "agent.dead")
	if dead == nil {
		t.Fatalf("expected agent.dead event, got %#v", events)
	}
	if dead.NodeID != "node-1" {
		t.Fatalf("expected node-1, got %q", dead.NodeID)
	}
	if dead.Data["pid"] != 1234 {
		t.Fatalf("expected pid 1234, got %v", dead.Data["pid"])
	}
	if dead.Data["on_process_dead"] != string(coreworkflow.ResilienceRestart) {
		t.Fatalf("expected on_process_dead=restart, got %v", dead.Data["on_process_dead"])
	}
}

func TestWatchdogEmitsLongRunningAfterSoftTimeout(t *testing.T) {
	startedAt := time.Now().Add(-2 * time.Hour) // already past the 1s threshold
	handle := &fakeProviderHandle{pid: 999, startedAt: startedAt}
	emitter := &captureEmitter{}
	wd := NewWatchdog(handle, WatchdogConfig{
		Provider:         "fake",
		PollEvery:        20 * time.Millisecond,
		SoftTimeout:      1 * time.Second,
		LongRunningEvery: 30 * time.Millisecond,
		Hooks: WatchdogHooks{
			Emitter:       emitter,
			NodeID:        "node-2",
			OnLongRunning: coreworkflow.ResilienceWarn,
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	go wd.Run(ctx)
	time.Sleep(80 * time.Millisecond)
	cancel()
	wd.Stop()

	events := emitter.snapshot()
	if findEvent(events, "node.long_running") == nil {
		t.Fatalf("expected node.long_running event, got %#v", events)
	}
}

func TestWatchdogSignalsLongRunningPause(t *testing.T) {
	startedAt := time.Now().Add(-2 * time.Hour)
	handle := &fakeProviderHandle{pid: 999, startedAt: startedAt}
	emitter := &captureEmitter{}
	wd := NewWatchdog(handle, WatchdogConfig{
		Provider:         "fake",
		PollEvery:        20 * time.Millisecond,
		SoftTimeout:      1 * time.Second,
		LongRunningEvery: 30 * time.Millisecond,
		Hooks: WatchdogHooks{
			Emitter:       emitter,
			NodeID:        "node-2",
			OnLongRunning: coreworkflow.ResiliencePause,
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go wd.Run(ctx)
	select {
	case <-wd.LongRunning():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("expected long-running pause signal")
	}
	wd.Stop()

	events := emitter.snapshot()
	if findEvent(events, "node.long_running") == nil {
		t.Fatalf("expected node.long_running event, got %#v", events)
	}
}

func TestWatchdogDoesNotKill(t *testing.T) {
	handle := &fakeProviderHandle{pid: 1234, startedAt: time.Now()}
	emitter := &captureEmitter{}
	wd := NewWatchdog(handle, WatchdogConfig{
		Provider:  "fake",
		PollEvery: 10 * time.Millisecond,
		Hooks: WatchdogHooks{
			Emitter:       emitter,
			NodeID:        "node-3",
			OnProcessDead: coreworkflow.ResilienceFail,
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	go wd.Run(ctx)
	time.Sleep(30 * time.Millisecond)
	handle.dead.Store(true)
	select {
	case <-wd.Dead():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("watchdog did not detect process death")
	}
	cancel()
	wd.Stop()
	// The watchdog must not have any kill capability; we just
	// verify the handle is still considered "the handle" (i.e.
	// the watchdog never modifies it).
	if handle.pid != 1234 {
		t.Fatalf("watchdog modified pid: %d", handle.pid)
	}
}

var _ = coreports.ProviderHandle(nil) // ensure import is used
