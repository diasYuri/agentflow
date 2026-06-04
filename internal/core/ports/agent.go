package ports

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/core/run"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

type AgentProvider interface {
	Run(ctx context.Context, req AgentRequest) (AgentResult, error)
}

// AgentProviderWithHandle is the optional extension of AgentProvider that
// exposes the live subprocess handle to the runtime. Adapters that
// directly own the agent subprocess implement this; adapters backed by a
// black-box SDK can return a stub handle (e.g. best-effort liveness).
//
// Implementations must:
//   - Return a non-nil handle from RunWithHandle as long as the
//     subprocess was successfully launched, even if the call is
//     in progress. The runtime uses the handle to watch the PID for
//     death/restart events.
//   - On any non-success path, ensure the handle's Alive() reports the
//     truth. If the adapter cannot determine liveness (e.g. SDK-owned
//     process), Alive() must conservatively return true, nil to avoid
//     spurious "process died" events.
//   - If the context carries a ProviderLaunchChannel, the adapter
//     MUST send the live handle on the channel as soon as the
//     subprocess is launched, before driving the call to completion.
//     This is how the runtime's PID-watching watchdog gets an early
//     handle. Adapters that don't implement this simply don't send
//     on the channel; the watchdog degrades to a no-op.
type AgentProviderWithHandle interface {
	AgentProvider
	RunWithHandle(ctx context.Context, req AgentRequest) (AgentResult, ProviderHandle, error)
}

// providerLaunchChannelKey is the unexported context key under which
// adapters find the launch channel. The supervisor places the channel
// in the context before calling RunWithHandle; adapters send the
// live handle on it as soon as the subprocess is spawned.
type providerLaunchChannelKey struct{}

// ProviderLaunchChannel returns a buffered channel suitable for use
// as a launch notification. The supervisor places the channel in
// the context; the adapter sends a non-nil handle as soon as the
// subprocess is launched.
type ProviderLaunchChannel chan ProviderHandle

// WithProviderLaunchChannel attaches a launch channel to ctx. The
// returned context's adapter calls will signal the channel when the
// subprocess is launched. The channel is buffered (size 1) so the
// adapter never blocks.
func WithProviderLaunchChannel(ctx context.Context) (context.Context, ProviderLaunchChannel) {
	ch := make(ProviderLaunchChannel, 1)
	return context.WithValue(ctx, providerLaunchChannelKey{}, ch), ch
}

// ProviderLaunchChannelFromContext returns the launch channel stored
// in ctx, or nil if none. Adapters call this and, if non-nil, send
// the live handle on the channel.
func ProviderLaunchChannelFromContext(ctx context.Context) ProviderLaunchChannel {
	if ctx == nil {
		return nil
	}
	v := ctx.Value(providerLaunchChannelKey{})
	if v == nil {
		return nil
	}
	ch, _ := v.(ProviderLaunchChannel)
	return ch
}

// AgentProviderWithHealth is the optional extension that adapters use to
// expose a cheap "can this provider be used right now?" probe. The daemon
// uses this to drive the per-provider circuit breaker.
type AgentProviderWithHealth interface {
	AgentProvider
	ProviderHealthSelf() error
}

// NotifyLaunch sends h on the launch channel from ctx, if any. This
// is the standard way adapters signal that a subprocess is alive;
// adapters should call this immediately after cmd.Start() (or
// equivalent) returns successfully.
func NotifyLaunch(ctx context.Context, h ProviderHandle) {
	ch := ProviderLaunchChannelFromContext(ctx)
	if ch == nil {
		return
	}
	select {
	case ch <- h:
	default:
		// Channel full; supervisor is not listening. The
		// supervisor will fall back to a no-op watchdog.
	}
}

// ProviderHandle is a live handle to the agent subprocess that backs an
// in-flight agent call. The runtime watchdog polls Alive() to detect
// silent subprocess death; the supervisor reads PID() and StartedAt()
// for logging and circuit-breaker bookkeeping.
type ProviderHandle interface {
	// PID returns the OS process id of the agent subprocess. Returns 0
	// if the process is unknown (e.g. SDK-managed, for which liveness
	// is best-effort).
	PID() int
	// Alive reports whether the subprocess is still running. A non-nil
	// error means the process is definitely gone; the supervisor will
	// emit a ProviderError{Kind: Hung} if Alive() flips false while
	// the call is still in flight.
	Alive() error
	// StartedAt returns the wall-clock time the subprocess was
	// launched. Used for soft-timeout warnings.
	StartedAt() time.Time
}

// nopProviderHandle is the fallback handle returned when an
// AgentProvider does not implement RunWithHandle. It reports "always
// alive, no known PID" so the watchdog and supervisor degrade to a
// passive observer rather than the no-kill safety net.
type nopProviderHandle struct{}

func (nopProviderHandle) PID() int             { return 0 }
func (nopProviderHandle) Alive() error         { return nil }
func (nopProviderHandle) StartedAt() time.Time { return time.Time{} }

// WrapWithHandle returns a RunWithHandle view of p. If p already
// implements AgentProviderWithHandle, it is returned directly; otherwise
// a wrapper that runs the call and returns a nop handle is returned.
func WrapWithHandle(p AgentProvider) AgentProviderWithHandle {
	if h, ok := p.(AgentProviderWithHandle); ok {
		return h
	}
	return &runOnlyHandleProvider{p: p}
}

type runOnlyHandleProvider struct{ p AgentProvider }

func (r *runOnlyHandleProvider) Run(ctx context.Context, req AgentRequest) (AgentResult, error) {
	return r.p.Run(ctx, req)
}

func (r *runOnlyHandleProvider) RunWithHandle(ctx context.Context, req AgentRequest) (AgentResult, ProviderHandle, error) {
	res, err := r.p.Run(ctx, req)
	return res, nopProviderHandle{}, err
}

type AgentRequest struct {
	RunID        string
	NodeID       string
	InstanceID   string
	Attempt      int
	Provider     string
	Model        string
	System       string
	Prompt       string
	WorkingDir   string
	Env          map[string]string
	OutputSchema map[string]any
	Metadata     map[string]any
	Sandbox      workflow.SandboxSpec
}

type AgentResult struct {
	Text      string
	JSON      any
	RawEvents []AgentEvent
	Usage     *Usage
	Metadata  map[string]any
}

type Usage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
}

type AgentEvent struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type AgentProviderRegistry interface {
	Get(name string) (AgentProvider, bool)
	HasProvider(name string) bool
}

type ShellRunner interface {
	Run(ctx context.Context, req ShellRequest) (ShellResult, error)
}

type ShellRequest struct {
	Command        string
	Args           []string
	Stdin          string
	Shell          string
	WorkingDir     string
	Env            map[string]string
	MaxOutputBytes int64
}

type ShellResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

type ExtensionRunner interface {
	Run(ctx context.Context, req ExtensionRequest) (ExtensionResult, error)
	CloseRun(ctx context.Context, runID string) error
}

type ExtensionRequest struct {
	RunID          string
	NodeID         string
	InstanceID     string
	Attempt        int
	Extension      string
	ExtensionDir   string
	Script         string
	Operation      string
	Runtime        string
	Mode           string
	WorkingDir     string
	Env            map[string]string
	Payload        map[string]any
	MaxOutputBytes int64
}

type ExtensionResult struct {
	Output   any
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

type EventSink interface {
	Emit(ctx context.Context, event run.Event) error
	Close(ctx context.Context) error
}

type WorkflowRepository interface {
	Load(ctx context.Context, ref string) (*workflow.WorkflowSpec, string, error)
}

type RunRepository interface {
	CreateRun(ctx context.Context, meta run.RunMetadata) (run.RunHandle, error)
	SaveWorkflow(ctx context.Context, runID string, sourcePath string, normalized any, plan any) error
	SaveNodeResult(ctx context.Context, runID string, result run.NodeResult) error
	SaveCheckpoint(ctx context.Context, checkpoint run.Checkpoint) error
	LoadCheckpoint(ctx context.Context, runID string) (run.Checkpoint, error)
	ClearCheckpoint(ctx context.Context, runID string) error
	SaveArtifact(ctx context.Context, runID string, artifact run.Artifact, data []byte) error
	ListArtifacts(ctx context.Context, runID string) ([]run.Artifact, error)
	ReadArtifact(ctx context.Context, runID, artifactID string) ([]byte, run.Artifact, error)
	FinalizeRun(ctx context.Context, runID string, summary run.Summary) error
	RunDir(runID string) (string, bool)
}
