package daemon

import (
	"context"
	"log/slog"
	"sync"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

const (
	defaultBreakerWindowSize    = 10
	defaultBreakerDeathThresh   = 6
	defaultBreakerOpenFor       = 5 * time.Minute
	defaultBreakerProbeInterval = 30 * time.Second
)

// CircuitBreakerConfig tunes the daemon-level circuit breaker.
type CircuitBreakerConfig struct {
	// WindowSize is the number of recent events considered when
	// counting provider deaths. 0 → default (10).
	WindowSize int
	// DeathThreshold is the number of deaths inside the window
	// that causes the circuit to open. 0 → default (6).
	DeathThreshold int
	// OpenFor is how long the circuit stays open before a
	// background probe is allowed to close it. 0 → default (5m).
	OpenFor time.Duration
	// ProbeInterval is how often the background loop pings each
	// provider while a circuit is open. 0 → default (30s).
	ProbeInterval time.Duration
	// Now is the clock source (test-only).
	Now func() time.Time
}

func (c *CircuitBreakerConfig) defaults() {
	if c.WindowSize <= 0 {
		c.WindowSize = defaultBreakerWindowSize
	}
	if c.DeathThreshold <= 0 {
		c.DeathThreshold = defaultBreakerDeathThresh
	}
	if c.OpenFor <= 0 {
		c.OpenFor = defaultBreakerOpenFor
	}
	if c.ProbeInterval <= 0 {
		c.ProbeInterval = defaultBreakerProbeInterval
	}
	if c.Now == nil {
		c.Now = time.Now
	}
}

type providerBreakerState struct {
	deaths        []time.Time
	openUntil     time.Time
	openEventSent bool
	// lastPing records the most recent ping result for visibility.
	lastPingErr error
	// lastPingAt records the timestamp of the most recent ping.
	lastPingAt time.Time
}

// CircuitBreaker tracks per-provider death streaks and opens a
// circuit when too many deaths happen in a recent window. While
// the circuit is open the daemon auto-pauses incoming runs
// unless the request sets AllowUnhealthyProvider=true.
//
// A background probe (Start) pings each provider while a circuit
// is open. On a successful ping, the circuit closes and a
// provider.recovered event is emitted. The breaker never kills a
// subprocess; it only observes and signals.
type CircuitBreaker struct {
	cfg     CircuitBreakerConfig
	health  *coreports.MultiProviderHealth
	events  coreports.EventSink
	logger  *slog.Logger
	names   []string

	mu        sync.Mutex
	providers map[string]*providerBreakerState

	stopCh  chan struct{}
	doneCh  chan struct{}
	started bool
}

// NewCircuitBreaker constructs a breaker. health is the registry
// the breaker pings through; events is the sink that receives
// provider.unhealthy / provider.recovered events; names is the
// set of provider names to manage (e.g. "codex", "claude", "pi").
func NewCircuitBreaker(cfg CircuitBreakerConfig, health *coreports.MultiProviderHealth, events coreports.EventSink, logger *slog.Logger, names ...string) *CircuitBreaker {
	cfg.defaults()
	if logger == nil {
		logger = slog.Default()
	}
	cb := &CircuitBreaker{
		cfg:       cfg,
		health:    health,
		events:    events,
		logger:    logger,
		names:     append([]string(nil), names...),
		providers: make(map[string]*providerBreakerState, len(names)),
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	for _, n := range names {
		cb.providers[n] = &providerBreakerState{}
	}
	return cb
}

// Start launches the background probe loop. Cancel ctx or call
// Stop to terminate. The loop pings each provider on every
// ProbeInterval tick; it acts only on providers with an open
// circuit (closing on success).
func (cb *CircuitBreaker) Start(ctx context.Context) {
	if cb == nil {
		return
	}
	cb.mu.Lock()
	if cb.started {
		cb.mu.Unlock()
		return
	}
	cb.started = true
	cb.mu.Unlock()
	go cb.probeLoop(ctx)
}

func (cb *CircuitBreaker) Stop() {
	if cb == nil {
		return
	}
	cb.mu.Lock()
	if !cb.started {
		cb.mu.Unlock()
		return
	}
	cb.mu.Unlock()
	select {
	case <-cb.stopCh:
		return
	default:
		close(cb.stopCh)
	}
	<-cb.doneCh
}

func (cb *CircuitBreaker) probeLoop(ctx context.Context) {
	defer close(cb.doneCh)
	ticker := time.NewTicker(cb.cfg.ProbeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-cb.stopCh:
			return
		case <-ticker.C:
			cb.probeAll(ctx)
		}
	}
}

func (cb *CircuitBreaker) probeAll(ctx context.Context) {
	now := cb.cfg.Now()
	for _, name := range cb.names {
		open := cb.isOpenAt(name, now)
		if !open {
			continue
		}
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := cb.health.Ping(pingCtx, name)
		cancel()
		cb.recordPingResult(name, err, now)
		if err == nil {
			cb.closeCircuit(ctx, name, now)
		}
	}
}

// RecordDeath records a process-death incident for the given
// provider. When the rolling-window count crosses the configured
// threshold the circuit opens, an openUntil is set, and a
// provider.unhealthy event is emitted (once per open cycle).
func (cb *CircuitBreaker) RecordDeath(name string) {
	if cb == nil {
		return
	}
	cb.recordEvent(name, cb.cfg.Now(), true)
}

// RecordSuccess records a successful agent call. On success the
// breaker does NOT clear the death counter (deaths are sticky for
// the window) but the running status is updated. Successful calls
// while a circuit is open do not auto-close it — only a positive
// ping does.
func (cb *CircuitBreaker) RecordSuccess(name string) {
	if cb == nil {
		return
	}
	cb.recordEvent(name, cb.cfg.Now(), false)
}

func (cb *CircuitBreaker) recordEvent(name string, now time.Time, isDeath bool) {
	cb.mu.Lock()
	state, ok := cb.providers[name]
	if !ok {
		cb.providers[name] = &providerBreakerState{}
		state = cb.providers[name]
	}
	if isDeath {
		state.deaths = append(state.deaths, now)
	}
	cb.trimLocked(state, now)
	wasOpen := !state.openUntil.IsZero() && now.Before(state.openUntil)
	count := len(state.deaths)
	cb.mu.Unlock()

	if isDeath && count >= cb.cfg.DeathThreshold && !wasOpen {
		cb.openCircuit(name, now)
	}
}

func (cb *CircuitBreaker) trimLocked(state *providerBreakerState, now time.Time) {
	if len(state.deaths) == 0 {
		return
	}
	cutoff := now.Add(-time.Duration(cb.cfg.WindowSize) * time.Minute)
	idx := 0
	for ; idx < len(state.deaths); idx++ {
		if state.deaths[idx].After(cutoff) {
			break
		}
	}
	if idx > 0 {
		state.deaths = append([]time.Time(nil), state.deaths[idx:]...)
	}
	if len(state.deaths) > cb.cfg.WindowSize {
		state.deaths = state.deaths[len(state.deaths)-cb.cfg.WindowSize:]
	}
}

func (cb *CircuitBreaker) openCircuit(name string, now time.Time) {
	cb.mu.Lock()
	state, ok := cb.providers[name]
	if !ok {
		state = &providerBreakerState{}
		cb.providers[name] = state
	}
	already := !state.openUntil.IsZero() && now.Before(state.openUntil)
	if !already {
		state.openUntil = now.Add(cb.cfg.OpenFor)
		state.openEventSent = true
	}
	cb.mu.Unlock()
	if already {
		return
	}
	cb.health.Set(name, coreports.ProviderHealthStatus{
		Name:        name,
		Available:   false,
		Reason:      "process_death_streak",
		CircuitOpen: true,
	})
	cb.emitEvent("provider.unhealthy", name, map[string]any{
		"reason":            "process_death_streak",
		"window_size":       cb.cfg.WindowSize,
		"death_threshold":   cb.cfg.DeathThreshold,
		"open_for_seconds":  int(cb.cfg.OpenFor.Seconds()),
		"recent_deaths":     cb.recentDeathCount(name),
		"open_until_iso":    state.openUntil.UTC().Format(time.RFC3339),
	})
	cb.logger.Warn("provider circuit opened", "provider", name, "open_for", cb.cfg.OpenFor, "recent_deaths", cb.recentDeathCount(name))
}

func (cb *CircuitBreaker) closeCircuit(ctx context.Context, name string, now time.Time) {
	cb.mu.Lock()
	state, ok := cb.providers[name]
	if !ok {
		cb.mu.Unlock()
		return
	}
	if state.openUntil.IsZero() {
		cb.mu.Unlock()
		return
	}
	state.openUntil = time.Time{}
	state.openEventSent = false
	state.deaths = state.deaths[:0]
	cb.mu.Unlock()
	cb.health.Set(name, coreports.ProviderHealthStatus{
		Name:      name,
		Available: true,
		Reason:    "ping_ok",
	})
	cb.emitEvent("provider.recovered", name, map[string]any{
		"reason": "ping_ok",
	})
	cb.logger.Info("provider circuit closed", "provider", name)
}

func (cb *CircuitBreaker) recordPingResult(name string, err error, now time.Time) {
	cb.mu.Lock()
	state, ok := cb.providers[name]
	if !ok {
		state = &providerBreakerState{}
		cb.providers[name] = state
	}
	state.lastPingErr = err
	state.lastPingAt = now
	cb.mu.Unlock()
}

// IsOpen reports whether the circuit is currently open for the
// given provider. A circuit is open if openUntil is in the future
// AND the rolling death count is at or above the threshold.
func (cb *CircuitBreaker) IsOpen(name string) bool {
	if cb == nil {
		return false
	}
	return cb.isOpenAt(name, cb.cfg.Now())
}

func (cb *CircuitBreaker) isOpenAt(name string, now time.Time) bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	state, ok := cb.providers[name]
	if !ok {
		return false
	}
	if state.openUntil.IsZero() || !now.Before(state.openUntil) {
		return false
	}
	return len(state.deaths) >= cb.cfg.DeathThreshold
}

func (cb *CircuitBreaker) recentDeathCount(name string) int {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	state, ok := cb.providers[name]
	if !ok {
		return 0
	}
	return len(state.deaths)
}

// Status returns the current ProviderHealthStatus for a single
// provider, combining the cached ping result with the circuit
// state.
func (cb *CircuitBreaker) Status(name string) coreports.ProviderHealthStatus {
	if cb == nil {
		return coreports.ProviderHealthStatus{Name: name, Available: false, Reason: "no_breaker"}
	}
	st := cb.health.Status(name)
	if cb.IsOpen(name) {
		st.CircuitOpen = true
		st.Available = false
		if st.Reason == "" || st.Reason == "not_registered" {
			st.Reason = "process_death_streak"
		}
	}
	return st
}

// AllStatus returns a snapshot of every provider's status.
func (cb *CircuitBreaker) AllStatus() []coreports.ProviderHealthStatus {
	if cb == nil {
		return nil
	}
	out := make([]coreports.ProviderHealthStatus, 0, len(cb.names))
	for _, n := range cb.names {
		out = append(out, cb.Status(n))
	}
	return out
}

func (cb *CircuitBreaker) emitEvent(eventType, name string, data map[string]any) {
	if cb.events == nil {
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	data["provider"] = name
	_ = cb.events.Emit(context.Background(), corerun.Event{
		Type: eventType,
		Data: data,
	})
}
