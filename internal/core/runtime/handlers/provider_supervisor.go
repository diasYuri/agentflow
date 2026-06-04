package handlers

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// SupervisorConfig configures the per-attempt supervisor that owns
// the provider subprocess lifecycle.
type SupervisorConfig struct {
	NodeID           string
	Provider         string
	InstanceID       string
	Attempt          int
	Resilience       coreworkflow.ResilienceSpec
	Debug            bool
	Hooks            WatchdogHooks
	Path             []string
	Now              func() time.Time
	LongRunningEvery time.Duration
}

// SupervisorOutcome is the result of a single attempt as observed by
// the supervisor. The executor turns this into a NodeResult.
type SupervisorOutcome struct {
	// Result is the agent result on success. Empty on failure.
	Result coreports.AgentResult
	// Err is the terminal error. nil means success.
	Err error
	// ProviderError holds the typed ProviderError for downstream
	// routing. The supervisor always wraps non-success paths in a
	// ProviderError.
	ProviderError *coreports.ProviderError
	// RestartCount is the number of process restarts the supervisor
	// performed before the terminal outcome.
	RestartCount int
	// PauseRequested is true when the supervisor wants the executor
	// to translate the outcome into a run pause with reason
	// "provider_unhealthy".
	PauseRequested bool
}

// Supervisor owns a single attempt's provider subprocess. It is the
// only component that:
//
//   - Calls AgentProvider.RunWithHandle (or Run via the
//     WrapWithHandle fallback).
//   - Starts the PID-watching watchdog as soon as the adapter
//     signals (via the launch channel) that the subprocess is up.
//   - Restarts on silent death, bounded by the resilience policy.
//   - Distinguishes "process died" from "user cancelled" so the
//     runtime never confuses the two.
//
// The supervisor never kills a running subprocess. Cancellation of
// the caller's context is the ONLY kill path, and even that is
// delegated to the provider adapter (which has been rewritten to
// only kill on ctx.Done).
type Supervisor struct {
	cfg     SupervisorConfig
	now     func() time.Time
	attempt atomic.Int32
}

// NewSupervisor constructs a supervisor. cfg.Resilience is merged
// with the system defaults via coreworkflow.EffectiveResilience.
func NewSupervisor(cfg SupervisorConfig) *Supervisor {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Hooks.OnLongRunning == "" {
		cfg.Hooks.OnLongRunning = coreworkflow.ResilienceWarn
	}
	if cfg.Hooks.OnProcessDead == "" {
		cfg.Hooks.OnProcessDead = coreworkflow.ResilienceRestart
	}
	if cfg.LongRunningEvery <= 0 {
		cfg.LongRunningEvery = 5 * time.Minute
	}
	node := coreworkflow.NodeSpec{Resilience: &cfg.Resilience}
	cfg.Resilience = coreworkflow.EffectiveResilience(node)
	return &Supervisor{cfg: cfg, now: cfg.Now}
}

// RunOnce performs a single attempt under the configured resilience
// policy. See type comment for termination conditions.
func (s *Supervisor) RunOnce(ctx context.Context, provider coreports.AgentProvider, req coreports.AgentRequest) SupervisorOutcome {
	providerWithHandle, _ := provider.(coreports.AgentProviderWithHandle)
	if providerWithHandle == nil {
		providerWithHandle = coreports.WrapWithHandle(provider)
	}

	for {
		restartIndex := int(s.attempt.Add(1)) - 1
		if restartIndex > s.cfg.Resilience.MaxProcessRestarts {
			pe := coreports.NewProviderError(coreports.ProviderErrorHung, s.cfg.Provider, fmt.Errorf("provider process died %d times, exceeding max_process_restarts=%d", restartIndex, s.cfg.Resilience.MaxProcessRestarts))
			return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex - 1}
		}
		if restartIndex > 0 {
			s.emit(ctx, corerun.Event{
				Type:       "agent.process_restart",
				NodeID:     s.cfg.NodeID,
				InstanceID: s.cfg.InstanceID,
				Attempt:    s.cfg.Attempt,
				Data: map[string]any{
					"provider":             s.cfg.Provider,
					"restart":              restartIndex,
					"max_process_restarts": s.cfg.Resilience.MaxProcessRestarts,
					"on_process_dead":      string(s.cfg.Resilience.OnProcessDead),
				},
			})
		}

		// Attach the launch channel so the adapter can signal
		// "subprocess is up" before the call returns.
		callCtx, cancelCall := context.WithCancel(ctx)
		launchCtx, launchCh := coreports.WithProviderLaunchChannel(callCtx)

		type callResult struct {
			res    coreports.AgentResult
			handle coreports.ProviderHandle
			err    error
		}
		resultCh := make(chan callResult, 1)
		go func() {
			res, handle, err := providerWithHandle.RunWithHandle(launchCtx, req)
			resultCh <- callResult{res: res, handle: handle, err: err}
		}()

		// Race: launch signal, call returns, ctx cancel. Start
		// the watchdog as soon as the launch signal fires.
		var wd *Watchdog

		var r callResult
		var callReturned bool

		for !callReturned {
			select {
			case <-ctx.Done():
				cancelCall()
				return SupervisorOutcome{
					Err:           coreports.NewProviderError(coreports.ProviderErrorCancelled, s.cfg.Provider, ctx.Err()),
					ProviderError: coreports.NewProviderError(coreports.ProviderErrorCancelled, s.cfg.Provider, ctx.Err()),
					RestartCount:  restartIndex,
				}
			case h := <-launchCh:
				if h != nil && h.PID() != 0 {
					wd = NewWatchdog(h, WatchdogConfig{
						Provider:         s.cfg.Provider,
						Attempt:          s.cfg.Attempt,
						InstanceID:       s.cfg.InstanceID,
						PollEvery:        time.Duration(s.cfg.Resilience.WatchdogIntervalSeconds) * time.Second,
						SoftTimeout:      time.Duration(s.cfg.Resilience.SoftTimeoutSeconds) * time.Second,
						LongRunningEvery: s.cfg.LongRunningEvery,
						Debug:            s.cfg.Debug,
						Hooks:            s.cfg.Hooks,
					})
					wdCtx, wdCancel := context.WithCancel(ctx)
					go wd.Run(wdCtx)
					defer func() {
						wdCancel()
						wd.Stop()
					}()
				}
			case r = <-resultCh:
				callReturned = true
			case <-wdDeathCh(wd):
				// Watchdog observed process death. Cancel
				// the call; if it returns within 2s, use
				// its result, otherwise surface Hung.
				cancelCall()
				select {
				case r = <-resultCh:
					callReturned = true
				case <-time.After(2 * time.Second):
					pe := coreports.NewProviderError(coreports.ProviderErrorHung, s.cfg.Provider, errors.New("provider process died; call did not return after watchdog cancellation"))
					s.notifyDeath(ctx)
					return s.routeDeathOutcome(restartIndex, pe)
				}
			case <-wdLongRunningCh(wd):
				cancelCall()
				pe := coreports.NewProviderError(coreports.ProviderErrorHung, s.cfg.Provider, errors.New("provider exceeded soft timeout"))
				return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex, PauseRequested: true}
			}
		}
		cancelCall()

		out := s.routeOutcome(restartIndex, r.res, r.handle, r.err)
		if out.Err != nil && coreports.IsProcessDeath(out.Err) {
			s.notifyDeath(ctx)
		}
		if out.Err == nil {
			s.notifySuccess()
		}
		if s.shouldRestart(out) {
			continue
		}
		return out
	}
}

func (s *Supervisor) notifyDeath(ctx context.Context) {
	cb := s.cfg.Hooks.OnProviderDeath
	if cb == nil {
		return
	}
	cb(s.cfg.Provider)
	_ = ctx
}

func (s *Supervisor) notifySuccess() {
	cb := s.cfg.Hooks.OnProviderSuccess
	if cb == nil {
		return
	}
	cb(s.cfg.Provider)
}

func (s *Supervisor) routeOutcome(restartIndex int, res coreports.AgentResult, handle coreports.ProviderHandle, err error) SupervisorOutcome {
	if err == nil {
		return SupervisorOutcome{Result: res, RestartCount: restartIndex}
	}
	pe := coreports.AsProviderError(err)
	if pe == nil {
		pe = coreports.NewProviderError(coreports.ProviderErrorProcessExited, s.cfg.Provider, err)
	}
	out := SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex}
	// Process death detected via the call's own return: apply
	// the on_process_dead policy here too, so a call that
	// returns Hung/ProcessExited (without watchdog involvement)
	// also gets routed to fail/pause/restart.
	if coreports.IsProcessDeath(pe) {
		switch s.cfg.Resilience.OnProcessDead {
		case coreworkflow.ResilienceFail:
			// already terminal
		case coreworkflow.ResiliencePause:
			out.PauseRequested = true
		case coreworkflow.ResilienceRestart, "":
			// shouldRestart will return true; do nothing here
		}
	}
	return out
}

func (s *Supervisor) routeDeathOutcome(restartIndex int, pe *coreports.ProviderError) SupervisorOutcome {
	switch s.cfg.Resilience.OnProcessDead {
	case coreworkflow.ResilienceFail:
		return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex}
	case coreworkflow.ResiliencePause:
		return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex, PauseRequested: true}
	case coreworkflow.ResilienceRestart, "":
		// Signal restart: shouldRestart will return true.
		return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex}
	}
	return SupervisorOutcome{Err: pe, ProviderError: pe, RestartCount: restartIndex}
}

// shouldRestart returns true when the outcome is a process death
// under a "restart" policy.
func (s *Supervisor) shouldRestart(out SupervisorOutcome) bool {
	if out.Err == nil {
		return false
	}
	if !coreports.IsProcessDeath(out.Err) {
		return false
	}
	if s.cfg.Resilience.OnProcessDead != coreworkflow.ResilienceRestart {
		return false
	}
	return true
}

func (s *Supervisor) emit(ctx context.Context, event corerun.Event) {
	if s.cfg.Hooks.Emitter == nil {
		return
	}
	if len(s.cfg.Path) > 0 {
		event.Path = append([]string(nil), s.cfg.Path...)
	}
	_ = s.cfg.Hooks.Emitter.emitState(ctx, s.cfg.Hooks.State, event)
}

// wdDeathCh returns a channel that is closed when the watchdog
// reports process death. If the watchdog is nil, returns a nil
// channel so the select case is disabled.
func wdDeathCh(wd *Watchdog) <-chan struct{} {
	if wd == nil {
		return nil
	}
	return wd.Dead()
}

func wdLongRunningCh(wd *Watchdog) <-chan struct{} {
	if wd == nil {
		return nil
	}
	return wd.LongRunning()
}
