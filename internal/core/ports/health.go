package ports

import (
	"context"
	"fmt"
	"sort"
	"sync/atomic"
)

// ProviderHealthStatus describes the current health of a single provider.
type ProviderHealthStatus struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	// Reason is set when Available is false; describes why the provider
	// was marked unhealthy (e.g. "ping_failed", "process_death_streak").
	Reason string `json:"reason,omitempty"`
	// CircuitOpen is true when the daemon-level circuit breaker has
	// tripped and the provider is being treated as unhealthy.
	CircuitOpen bool `json:"circuit_open"`
}

// ProviderHealth is the port used by the daemon to probe whether a
// provider can be used right now. Adapters implement this with a cheap
// subprocess ping (e.g. `codex --version`, `claude --version`).
type ProviderHealth interface {
	// Ping invokes the provider's CLI in a one-shot mode that exits
	// without performing any real work. A nil error means the binary
	// is reachable and responsive.
	Ping(ctx context.Context, name string) error
	// Status returns the latest known health for a provider. The daemon
	// may cache this in memory.
	Status(name string) ProviderHealthStatus
}

// MultiProviderHealth is a registry-level implementation that tracks
// per-provider status and exposes it through a stable interface.
type MultiProviderHealth struct {
	pings  map[string]func(context.Context) error
	status atomic.Pointer[map[string]ProviderHealthStatus]
}

// NewMultiProviderHealth constructs a registry. name→ping is the lookup
// table; missing entries are reported as "not_registered" unhealthy.
func NewMultiProviderHealth(pings map[string]func(context.Context) error) *MultiProviderHealth {
	m := &MultiProviderHealth{pings: pings}
	empty := make(map[string]ProviderHealthStatus, len(pings))
	m.status.Store(&empty)
	return m
}

// Ping implements ProviderHealth.
func (m *MultiProviderHealth) Ping(ctx context.Context, name string) error {
	ping, ok := m.pings[name]
	if !ok {
		return fmt.Errorf("provider %q: not registered", name)
	}
	return ping(ctx)
}

// Set updates the cached status for a provider.
func (m *MultiProviderHealth) Set(name string, st ProviderHealthStatus) {
	cur := m.status.Load()
	if cur == nil {
		empty := make(map[string]ProviderHealthStatus)
		cur = &empty
	}
	next := make(map[string]ProviderHealthStatus, len(*cur)+1)
	for k, v := range *cur {
		next[k] = v
	}
	if st.Name == "" {
		st.Name = name
	}
	next[name] = st
	m.status.Store(&next)
}

// Status implements ProviderHealth.
func (m *MultiProviderHealth) Status(name string) ProviderHealthStatus {
	cur := m.status.Load()
	if cur == nil {
		return ProviderHealthStatus{Name: name, Available: false, Reason: "unknown"}
	}
	if st, ok := (*cur)[name]; ok {
		return st
	}
	return ProviderHealthStatus{Name: name, Available: false, Reason: "not_registered"}
}

func (m *MultiProviderHealth) Names() []string {
	out := make([]string, 0, len(m.pings))
	for name := range m.pings {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// All returns a snapshot of every cached status. The daemon uses this to
// power the /v1/providers/health endpoint.
func (m *MultiProviderHealth) All() []ProviderHealthStatus {
	cur := m.status.Load()
	if cur == nil {
		return nil
	}
	out := make([]ProviderHealthStatus, 0, len(*cur))
	for _, v := range *cur {
		out = append(out, v)
	}
	return out
}
