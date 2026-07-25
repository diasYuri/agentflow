package bootstrap

import (
	"context"
	"io"

	claudeagent "github.com/diasYuri/agentflow/internal/adapters/agent/claude"
	codexagent "github.com/diasYuri/agentflow/internal/adapters/agent/codex"
	fakeagent "github.com/diasYuri/agentflow/internal/adapters/agent/fake"
	opencodeagent "github.com/diasYuri/agentflow/internal/adapters/agent/opencode"
	piagent "github.com/diasYuri/agentflow/internal/adapters/agent/pi"
	"github.com/diasYuri/agentflow/internal/adapters/events/jsonl"
	"github.com/diasYuri/agentflow/internal/adapters/events/multi"
	"github.com/diasYuri/agentflow/internal/adapters/events/stdout"
	extensionrpc "github.com/diasYuri/agentflow/internal/adapters/extension/rpc"
	runrepo "github.com/diasYuri/agentflow/internal/adapters/runrepo/local"
	"github.com/diasYuri/agentflow/internal/adapters/shell"
	gitworktree "github.com/diasYuri/agentflow/internal/adapters/worktree/git"
	yamlrepo "github.com/diasYuri/agentflow/internal/adapters/yaml"
	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/ports"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
)

type RuntimeOptions struct {
	CodexPath        string
	ClaudePath       string
	PiPath           string
	OpencodePath     string
	FakeProviderPath string
	LogFormat        string
	EventsJSONL      string
	EventWriter      io.Writer
	// DisableStdoutSink is an explicit kill switch for
	// the line-oriented stdout event sink. When true,
	// the runtime does not construct the sink even if
	// EventWriter is non-nil. The goal TUI sets this to
	// true so raw event lines never interleave with the
	// bubbletea render. Belt-and-suspenders: even if a
	// future caller accidentally sets EventWriter, the
	// TUI stays clean.
	DisableStdoutSink bool
	RunRoot           string
	Workflows         ports.WorkflowRepository
}

// NewProviderHealthRegistry builds a *MultiProviderHealth from the
// given binary paths. Each adapter's ProviderHealthSelf is wrapped
// in a context-aware ping closure. The fake provider is included
// when its path is non-empty.
func NewProviderHealthRegistry(opts RuntimeOptions) *ports.MultiProviderHealth {
	providers := agentProviders(opts)
	pings := make(map[string]func(context.Context) error, len(providers))
	for name, p := range providers {
		healthAware, ok := p.(ports.AgentProviderWithHealth)
		if !ok {
			continue
		}
		provider := healthAware
		pings[name] = func(ctx context.Context) error {
			pingDone := make(chan error, 1)
			go func() {
				pingDone <- provider.ProviderHealthSelf()
			}()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-pingDone:
				return err
			}
		}
	}
	return ports.NewMultiProviderHealth(pings)
}

// agentProviders returns the map of name→AgentProvider used by the
// use case, so the health registry can mirror it. Exposed for the
// daemon wiring; the use case itself still constructs it
// internally.
func agentProviders(opts RuntimeOptions) map[string]ports.AgentProvider {
	providers := map[string]ports.AgentProvider{
		"codex":    codexagent.New(opts.CodexPath),
		"claude":   claudeagent.New(opts.ClaudePath),
		"pi":       piagent.New(opts.PiPath),
		"opencode": opencodeagent.New(opts.OpencodePath),
	}
	if opts.FakeProviderPath != "" {
		if fakeProv, err := fakeagent.NewFromPath(opts.FakeProviderPath); err == nil {
			providers["fake"] = fakeProv
		}
	}
	return providers
}

// AgentV2Providers returns the v2 (agentv2.Provider) implementations
// of each adapter, keyed by the same names used by agentProviders.
// These power callers that need session resume, typed events, and
// structured retries — currently the `agentflow goal` orchestrator,
// which runs multi-turn conversations against a single provider. The
// runtime executor still uses the v1 path, so this map is only
// consulted by callers that opt into v2 directly.
//
// The fake provider is included when its path is non-empty and its
// v2 surface is non-nil. The fake adapter is unique among v2
// providers in that it does NOT reuse a single *Provider struct for
// v1/v2 — it exposes two parallel types. We bridge them here by
// returning the v2 Provider directly.
func AgentV2Providers(opts RuntimeOptions) map[string]agentv2.Provider {
	providers := map[string]agentv2.Provider{
		"codex":    codexagent.New(opts.CodexPath),
		"claude":   claudeagent.New(opts.ClaudePath),
		"pi":       piagent.New(opts.PiPath),
		"opencode": opencodeagent.New(opts.OpencodePath),
	}
	if opts.FakeProviderPath != "" {
		if fakeProv, err := fakeagent.NewFromPath(opts.FakeProviderPath); err == nil {
			providers["fake"] = fakeProv
		}
	}
	return providers
}

func NewRunWorkflowUseCase(opts RuntimeOptions) (*runworkflow.RunWorkflowUseCase, error) {
	eventSink, err := jsonl.New(opts.EventsJSONL)
	if err != nil {
		return nil, err
	}
	var sink ports.EventSink = eventSink
	if opts.EventWriter != nil && !opts.DisableStdoutSink {
		logFormat := opts.LogFormat
		if logFormat == "" {
			logFormat = "text"
		}
		sink = multi.New(eventSink, stdout.New(opts.EventWriter, logFormat))
	}
	providers := agentProviders(opts)
	if opts.FakeProviderPath != "" {
		fakeProv, err := fakeagent.NewFromPath(opts.FakeProviderPath)
		if err != nil {
			return nil, err
		}
		providers["fake"] = fakeProv
	}
	registry := ports.NewStaticAgentProviderRegistry(providers)
	worktreeRegistry := ports.NewStaticWorktreeProviderRegistry(map[string]ports.WorktreeProvider{
		"git": gitworktree.New(shell.NewRunner()),
	})
	workflows := opts.Workflows
	if workflows == nil {
		workflows = yamlrepo.NewWorkflowRepository()
	}
	return &runworkflow.RunWorkflowUseCase{
		Workflows:  workflows,
		Runs:       runrepo.New(opts.RunRoot),
		Events:     sink,
		Agents:     registry,
		Shell:      shell.NewRunner(),
		Extensions: extensionrpc.New(""),
		Worktrees:  worktreeRegistry,
	}, nil
}
