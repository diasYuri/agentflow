package daemon

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

type captureSink struct {
	mu     sync.Mutex
	events []corerun.Event
}

func (c *captureSink) Emit(_ context.Context, e corerun.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
	return nil
}

func (c *captureSink) Close(_ context.Context) error { return nil }

func (c *captureSink) snapshot() []corerun.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]corerun.Event, len(c.events))
	copy(out, c.events)
	return out
}

func newTestBreaker(t *testing.T, ping func(ctx context.Context) error, sink coreports.EventSink) *CircuitBreaker {
	t.Helper()
	pings := map[string]func(context.Context) error{
		"codex":  ping,
		"claude": ping,
		"pi":     ping,
	}
	health := coreports.NewMultiProviderHealth(pings)
	return NewCircuitBreaker(CircuitBreakerConfig{
		WindowSize:     10,
		DeathThreshold: 6,
		OpenFor:        5 * time.Minute,
		ProbeInterval:  30 * time.Second,
	}, health, sink, nil, "codex", "claude", "pi")
}

func TestCircuitBreaker_OpensAfterThreshold(t *testing.T) {
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	defer cb.Stop()

	for i := 0; i < 5; i++ {
		cb.RecordDeath("codex")
	}
	if cb.IsOpen("codex") {
		t.Fatal("circuit should not be open after 5 deaths (threshold 6)")
	}
	cb.RecordDeath("codex")
	if !cb.IsOpen("codex") {
		t.Fatal("circuit should be open after 6 deaths")
	}

	events := sink.snapshot()
	unhealthy := 0
	for _, e := range events {
		if e.Type == "provider.unhealthy" {
			unhealthy++
		}
	}
	if unhealthy != 1 {
		t.Fatalf("expected exactly 1 provider.unhealthy event, got %d", unhealthy)
	}
}

func TestCircuitBreaker_DoesNotOpenForOtherProviders(t *testing.T) {
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	defer cb.Stop()

	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}
	if !cb.IsOpen("codex") {
		t.Fatal("codex circuit should be open")
	}
	if cb.IsOpen("claude") {
		t.Fatal("claude circuit should be closed")
	}
	if cb.IsOpen("pi") {
		t.Fatal("pi circuit should be closed")
	}
}

func TestCircuitBreaker_ClosesAfterPing(t *testing.T) {
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	defer cb.Stop()

	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}
	if !cb.IsOpen("codex") {
		t.Fatal("circuit should be open after 6 deaths")
	}
	cb.probeAll(context.Background())
	if cb.IsOpen("codex") {
		t.Fatal("circuit should be closed after successful ping")
	}
	var recovered int
	for _, e := range sink.snapshot() {
		if e.Type == "provider.recovered" {
			recovered++
		}
	}
	if recovered != 1 {
		t.Fatalf("expected 1 provider.recovered event, got %d", recovered)
	}
}

func TestCircuitBreaker_NoRecoverOnFailedPing(t *testing.T) {
	sink := &captureSink{}
	failPing := func(_ context.Context) error { return context.DeadlineExceeded }
	cb := newTestBreaker(t, failPing, sink)
	defer cb.Stop()

	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}
	if !cb.IsOpen("codex") {
		t.Fatal("circuit should be open")
	}
	cb.probeAll(context.Background())
	if !cb.IsOpen("codex") {
		t.Fatal("circuit should remain open after failed ping")
	}
	for _, e := range sink.snapshot() {
		if e.Type == "provider.recovered" {
			t.Fatalf("unexpected provider.recovered event after failed ping")
		}
	}
}

func TestCircuitBreaker_RecordSuccessDoesNotClearDeaths(t *testing.T) {
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	defer cb.Stop()

	for i := 0; i < 5; i++ {
		cb.RecordDeath("codex")
	}
	cb.RecordSuccess("codex")
	if cb.IsOpen("codex") {
		t.Fatal("circuit should still be closed after 5 deaths even with success")
	}
	cb.RecordDeath("codex")
	if !cb.IsOpen("codex") {
		t.Fatal("circuit should be open after 6th death (success didn't clear the counter)")
	}
}

func TestCircuitBreaker_AllStatusIncludesCircuitState(t *testing.T) {
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	defer cb.Stop()
	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}
	byName := map[string]coreports.ProviderHealthStatus{}
	for _, s := range cb.AllStatus() {
		byName[s.Name] = s
	}
	if !byName["codex"].CircuitOpen {
		t.Fatal("codex status should show CircuitOpen=true")
	}
	if byName["claude"].CircuitOpen {
		t.Fatal("claude status should show CircuitOpen=false")
	}
}

func TestDefaultProviderNamesUsesRegisteredHealthProviders(t *testing.T) {
	health := coreports.NewMultiProviderHealth(map[string]func(context.Context) error{
		"pi":    func(context.Context) error { return nil },
		"codex": func(context.Context) error { return nil },
	})
	names := defaultProviderNames(health)
	if len(names) != 2 || names[0] != "codex" || names[1] != "pi" {
		t.Fatalf("expected registered provider names, got %#v", names)
	}
}

func TestManager_StartWorkflowAutoPausesWhenProviderUnhealthy(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(Config{RunRoot: filepath.Join(dir, "runs")}, nil, nil)
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	manager.SetCircuitBreaker(cb)
	defer cb.Stop()

	wfPath := writeTempWorkflow(t, dir, "codex", "hello")

	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}
	if !cb.IsOpen("codex") {
		t.Fatal("setup: circuit should be open")
	}

	run, err := manager.StartWorkflow(RunWorkflowRequest{WorkflowRef: wfPath})
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	if run.Status != corerun.RunPaused {
		t.Fatalf("expected status paused, got %s", run.Status)
	}
	if run.PauseReason != string(corerun.PauseReasonUnhealthyProvider) {
		t.Fatalf("expected pause_reason %q, got %q", corerun.PauseReasonUnhealthyProvider, run.PauseReason)
	}
	if !strings.Contains(run.Error, "circuit open") {
		t.Fatalf("expected error to mention circuit open, got %q", run.Error)
	}
}

func TestManager_AllowUnhealthyProviderBypassesGate(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(Config{RunRoot: filepath.Join(dir, "runs")}, nil, nil)
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	manager.SetCircuitBreaker(cb)
	defer cb.Stop()

	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}

	wfPath := writeTempWorkflow(t, dir, "codex", "hello")
	run, err := manager.StartWorkflow(RunWorkflowRequest{
		WorkflowRef:            wfPath,
		AllowUnhealthyProvider: true,
	})
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	if run.Status == corerun.RunPaused {
		t.Fatalf("expected non-paused status when AllowUnhealthyProvider=true, got %s", run.Status)
	}
}

func TestServer_ProviderHealthEndpoint(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(Config{RunRoot: filepath.Join(dir, "runs")}, nil, nil)
	sink := &captureSink{}
	cb := newTestBreaker(t, func(_ context.Context) error { return nil }, sink)
	manager.SetCircuitBreaker(cb)
	defer cb.Stop()
	for i := 0; i < 6; i++ {
		cb.RecordDeath("codex")
	}

	server := NewServer(Config{}, manager, time.Now(), func() {}, nil, nil)
	ts := httptest.NewServer(server.routes())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/providers/health")
	if err != nil {
		t.Fatalf("GET /v1/providers/health: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"circuit_open":true`) {
		t.Fatalf("expected circuit_open=true in response, got: %s", body)
	}
	if !strings.Contains(string(body), `"name":"codex"`) {
		t.Fatalf("expected codex in response, got: %s", body)
	}
}

func writeTempWorkflow(t *testing.T, dir, provider, prompt string) string {
	t.Helper()
	yaml := "name: cb-test\n" +
		"nodes:\n" +
		"  - id: greet\n" +
		"    kind: agent\n" +
		"    provider: " + provider + "\n" +
		"    prompt: " + prompt + "\n"
	path := filepath.Join(dir, "workflow.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatalf("write workflow: %v", err)
	}
	return path
}
