package handlers

import (
	"context"
	"sync"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// WatchdogEmitter is the minimal event surface the watchdog needs.
// The *Executor implements this via its emitState method.
type WatchdogEmitter interface {
	emitState(ctx context.Context, state *ExecutionState, event corerun.Event) error
}

// WatchdogHooks is the minimal event surface the watchdog needs. The
// Executor satisfies it via emitState; the watchdog itself does not
// depend on the full ExecutionState.
type WatchdogHooks struct {
	Emitter WatchdogEmitter
	State   *ExecutionState
	NodeID  string
	Path    []string
	// OnProcessDead is the policy the supervisor will apply when the
	// watchdog reports process death. Used only for the agent.dead
	// event's "action" field (operator visibility).
	OnProcessDead coreworkflow.ResiliencePolicy
	// OnLongRunning is the policy the watchdog embeds in
	// node.long_running events.
	OnLongRunning coreworkflow.ResiliencePolicy
	// OnProviderDeath is invoked by the supervisor on a real
	// process death (via the watchdog or a Hung call return).
	// User-cancelled runs do NOT trigger this. The daemon wires
	// this to its circuit breaker.
	OnProviderDeath func(provider string)
	// OnProviderSuccess is invoked by the supervisor when an
	// agent call returns without error. The daemon wires this
	// to its circuit breaker to record liveness.
	OnProviderSuccess func(provider string)
}

// WatchdogConfig controls how the PID-watching watchdog polls a
// provider handle.
type WatchdogConfig struct {
	Provider         string
	Attempt          int
	InstanceID       string
	PollEvery        time.Duration
	SoftTimeout      time.Duration
	LongRunningEvery time.Duration
	Debug            bool
	Hooks            WatchdogHooks
}

// Watchdog watches a ProviderHandle for silent death and for soft
// timeouts. The watchdog never kills the subprocess. It only
// observes and signals.
//
// Lifecycle:
//
//	wd := NewWatchdog(handle, cfg)
//	go wd.Run(ctx)
//	... later ...
//	wd.Stop()
type Watchdog struct {
	handle          coreports.ProviderHandle
	cfg             WatchdogConfig
	stopCh          chan struct{}
	doneCh          chan struct{}
	deadCh          chan struct{}
	longRunningCh   chan struct{}
	deadMu          sync.Mutex
	dead            bool
	longRunningOnce sync.Once
}

// NewWatchdog constructs a watchdog. cfg.PollEvery <= 0 defaults to
// 5s; cfg.LongRunningEvery <= 0 defaults to 5 minutes.
func NewWatchdog(handle coreports.ProviderHandle, cfg WatchdogConfig) *Watchdog {
	if cfg.PollEvery <= 0 {
		cfg.PollEvery = 5 * time.Second
	}
	if cfg.LongRunningEvery <= 0 {
		cfg.LongRunningEvery = 5 * time.Minute
	}
	if cfg.Hooks.OnLongRunning == "" {
		cfg.Hooks.OnLongRunning = coreworkflow.ResilienceWarn
	}
	if cfg.Hooks.OnProcessDead == "" {
		cfg.Hooks.OnProcessDead = coreworkflow.ResilienceRestart
	}
	return &Watchdog{
		handle:        handle,
		cfg:           cfg,
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
		deadCh:        make(chan struct{}),
		longRunningCh: make(chan struct{}),
	}
}

// Run drives the watchdog until ctx is cancelled or Stop is called.
// The watchdog performs three independent observations:
//
//  1. Liveness probe (every PollEvery): if Alive() returns a
//     non-nil error, the watchdog marks the process as dead, closes
//     Dead(), and emits an agent.dead event.
//  2. Soft-timeout warning (every LongRunningEvery after the
//     threshold): emits a node.long_running event.
//  3. agent.alive (debug-gated): emits every probe when Debug is
//     true.
//
// Run never kills the subprocess. The only side effect of detected
// death is the closed Dead() channel and the emitted event.
func (w *Watchdog) Run(ctx context.Context) {
	defer close(w.doneCh)

	if w.cfg.Debug {
		w.emit(ctx, corerun.Event{
			Type:       "agent.alive",
			NodeID:     w.cfg.Hooks.NodeID,
			InstanceID: w.cfg.InstanceID,
			Attempt:    w.cfg.Attempt,
			Data: map[string]any{
				"provider": w.cfg.Provider,
				"pid":      w.handle.PID(),
				"started":  w.handle.StartedAt(),
			},
		})
	}

	poll := time.NewTicker(w.cfg.PollEvery)
	defer poll.Stop()

	var softTimer *time.Ticker
	var softDeadline time.Time
	if w.cfg.SoftTimeout > 0 {
		softDeadline = w.handle.StartedAt().Add(w.cfg.SoftTimeout)
		softTimer = time.NewTicker(w.cfg.LongRunningEvery)
		defer softTimer.Stop()
	}

	for {
		select {
		case <-w.stopCh:
			return
		case <-ctx.Done():
			return
		case <-poll.C:
			if w.probeLiveness(ctx) {
				return
			}
			if w.cfg.Debug {
				w.emit(ctx, corerun.Event{
					Type:       "agent.alive",
					NodeID:     w.cfg.Hooks.NodeID,
					InstanceID: w.cfg.InstanceID,
					Attempt:    w.cfg.Attempt,
					Data: map[string]any{
						"provider": w.cfg.Provider,
						"pid":      w.handle.PID(),
					},
				})
			}
		case <-w.softTick(softTimer, softDeadline):
			w.emit(ctx, corerun.Event{
				Type:       "node.long_running",
				NodeID:     w.cfg.Hooks.NodeID,
				InstanceID: w.cfg.InstanceID,
				Attempt:    w.cfg.Attempt,
				Data: map[string]any{
					"provider":         w.cfg.Provider,
					"soft_timeout_sec": int(w.cfg.SoftTimeout.Seconds()),
					"elapsed_sec":      int(time.Since(w.handle.StartedAt()).Seconds()),
					"on_long_running":  string(w.cfg.Hooks.OnLongRunning),
				},
			})
			if w.cfg.Hooks.OnLongRunning == coreworkflow.ResiliencePause {
				w.longRunningOnce.Do(func() {
					close(w.longRunningCh)
				})
				return
			}
		}
	}
}

func (w *Watchdog) probeLiveness(ctx context.Context) bool {
	err := w.handle.Alive()
	if err == nil {
		return false
	}
	w.deadMu.Lock()
	if w.dead {
		w.deadMu.Unlock()
		return false
	}
	w.dead = true
	close(w.deadCh)
	w.deadMu.Unlock()
	errMsg := err.Error()
	w.emit(ctx, corerun.Event{
		Type:       "agent.dead",
		NodeID:     w.cfg.Hooks.NodeID,
		InstanceID: w.cfg.InstanceID,
		Attempt:    w.cfg.Attempt,
		Data: map[string]any{
			"provider":        w.cfg.Provider,
			"pid":             w.handle.PID(),
			"error":           errMsg,
			"on_process_dead": string(w.cfg.Hooks.OnProcessDead),
		},
	})
	return true
}

func (w *Watchdog) emit(ctx context.Context, event corerun.Event) {
	if w.cfg.Hooks.Emitter == nil {
		return
	}
	if len(w.cfg.Hooks.Path) > 0 {
		event.Path = append([]string(nil), w.cfg.Hooks.Path...)
	}
	_ = w.cfg.Hooks.Emitter.emitState(ctx, w.cfg.Hooks.State, event)
}

// Stop signals Run to exit and waits for it to drain. Idempotent.
func (w *Watchdog) Stop() {
	select {
	case <-w.stopCh:
	default:
		close(w.stopCh)
	}
	<-w.doneCh
}

// Dead returns a channel closed when the watchdog first observes the
// process as dead. Reads from this channel are the supervisor's
// "process died" trigger.
func (w *Watchdog) Dead() <-chan struct{} { return w.deadCh }

func (w *Watchdog) LongRunning() <-chan struct{} { return w.longRunningCh }

// softTick returns a channel that fires every LongRunningEvery
// after the deadline has been reached. Before the deadline, returns
// nil so the select case is disabled.
//
// We accept up to LongRunningEvery of drift between the configured
// soft-timeout threshold and the first emitted event, because
// creating a one-shot timer per attempt is not worth the complexity
// given that the threshold itself is 1h by default.
func (w *Watchdog) softTick(timer *time.Ticker, deadline time.Time) <-chan time.Time {
	if timer == nil {
		return nil
	}
	if time.Now().Before(deadline) {
		return nil
	}
	return timer.C
}
