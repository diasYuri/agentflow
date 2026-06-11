// Package goal implements the `agentflow goal` orchestrator: a
// runtime workflow generator driven by a multi-turn conversation
// with an agent provider (pi v2 by default).
//
// The orchestrator sits *above* the regular workflow runtime. It
// does not change the executor or persistence layer; instead, it:
//
//  1. Refines the user's free-form goal through a multi-turn
//     conversation (Resolver).
//  2. Asks the provider to emit a `WorkflowSpec` JSON document
//     constrained by a JSON schema (Generator).
//  3. Validates the generated spec against the existing workflow
//     validator and, on failure, feeds the errors back to the
//     provider for a bounded retry (Validator).
//  4. Persists the spec under the dynamic-runs directory and hands
//     it off to the regular RunWorkflowUseCase (Launcher).
//
// The package is intentionally small and side-effect free: every
// collaborator (provider, validator, launcher) is injected so the
// package can be tested in isolation using the fake provider.
package goal

import (
	"context"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/run"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

// Request is the top-level input to the orchestrator. It carries
// the raw goal, the orchestrator provider, the desired output dir,
// and knobs that govern the multi-turn loop and the generator's
// retry policy.
type Request struct {
	// Goal is the user's free-form description. Must be non-empty;
	// empty goals are rejected up front.
	Goal string

	// Provider is the v2 agent provider used as orchestrator
	// (e.g. "pi", "claude", "codex", "opencode", "fake"). Defaults
	// to "pi" when empty.
	Provider string

	// Model is forwarded to the provider's RunV2 request. Empty
	// means "use the provider's default".
	Model string

	// System is an optional override for the resolver/generator
	// system prompt. Useful for tests and for future customization.
	// When empty, the package's built-in prompts are used.
	System string

	// WorkingDir is the working directory for the generated
	// workflow. Empty means "use the current directory".
	WorkingDir string

	// Inputs are initial input values forwarded to the generated
	// workflow. They are also merged into the refinement context
	// so the orchestrator can see them.
	Inputs map[string]any

	// Vars are initial var values forwarded to the generated
	// workflow.
	Vars map[string]any

	// Tag is the run tag. Empty means "goal:<slug>", where the
	// slug is derived from the refined goal title.
	Tag string

	// RunID, when non-empty, is the explicit run ID to use.
	// Empty means the launcher picks one. Setting this is useful
	// for tests and for CLI commands that want to derive the
	// runID from the goal text (e.g. "goal-<slug>-<timestamp>").
	RunID string

	// MaxRefineRounds caps the number of resolver turns. Zero means
	// the package default (5). Negative disables the cap (useful
	// for tests).
	MaxRefineRounds int

	// MaxGenerateRetries caps the number of generator retries
	// after a validation failure. Zero means the package default
	// (3). Negative disables the cap.
	MaxGenerateRetries int

	// DryRun, when true, generates + validates the spec but does
	// not launch a run. The returned Result has a non-nil Spec
	// and a nil Run (or the Run fields zero-valued).
	DryRun bool

	// SavePath, when non-empty, copies the generated spec to the
	// given absolute path in addition to the per-run copy under
	// the dynamic-runs directory. Useful for sharing / re-running
	// the generated workflow by file.
	SavePath string
}

// Result is the orchestrator's outcome. It carries the refined
// goal summary, the generated spec, the run handle, and any
// diagnostic info useful for the CLI's summary.
type Result struct {
	// Refined is the orchestrator's structured understanding of
	// the goal, after multi-turn refinement.
	Refined *run.RefinedSummary

	// Spec is the generated workflow. Always non-nil on success.
	Spec *workflow.WorkflowSpec

	// SpecYAML is the YAML serialization of Spec, written to the
	// per-run directory. Always non-empty on success.
	SpecYAML string

	// SpecPath is the absolute path of the generated spec on disk.
	// Empty when the spec is in memory only (DryRun without
	// SavePath).
	SpecPath string

	// RunID is the assigned run ID. Empty on DryRun.
	RunID string

	// RunDir is the absolute run directory. Empty on DryRun.
	RunDir string

	// Turns is the number of resolver turns the orchestrator used
	// to converge on the refined goal. Exposed for telemetry.
	Turns int

	// GenerateAttempts is the number of generator calls (initial
	// + retries). Exposed for telemetry.
	GenerateAttempts int
}

// TurnInput is the input to the next resolver turn. Either
// UserMessage (the user's reply to the orchestrator) or Done
// (the user wants to abandon the conversation).
type TurnInput struct {
	UserMessage string
	Done        bool
}

// TurnOutput is the orchestrator's response to a turn. Exactly one
// of the following is set: Text (free-form orchestrator response,
// usually a question or a status update), Refined (the orchestrator
// converged and the resolver is done), or Error (the orchestrator
// failed and the resolver should surface the error to the caller).
type TurnOutput struct {
	// Text is the orchestrator's free-form text response. Set on
	// every turn that is not yet the "ready to generate" signal.
	Text string

	// NeedsUserInput is true when the orchestrator is asking the
	// user a question (e.g. ends with "?" or explicitly tags a
	// block as `<question>`). The CLI uses this to decide whether
	// to prompt the user or just print and proceed.
	NeedsUserInput bool

	// Refined is set when the orchestrator has produced a structured
	// summary and the conversation is over. The resolver returns
	// this and exits the loop.
	Refined *run.RefinedSummary
}

// ResolverTurn is the callback the CLI implements to drive the
// multi-turn loop. The resolver invokes Turn with the orchestrator's
// response; the callback presents the response to the user, reads
// their reply, and returns the next TurnInput. Returning
// `{Done: true}` aborts the conversation cleanly.
type ResolverTurn func(output TurnOutput) (TurnInput, error)

// ProviderSinkFunc adapts a function into an agentv2.Sink so the
// caller can react to events (e.g. stream turn deltas to the CLI).
type ProviderSinkFunc func(ctx context.Context, event agentv2.Event) error

func (f ProviderSinkFunc) Emit(ctx context.Context, event agentv2.Event) error {
	if f == nil {
		return nil
	}
	return f(ctx, event)
}

// NoopSink drops every event. Used by the non-interactive CLI
// path that does not stream orchestrator events to the user.
type NoopSink struct{}

// Emit implements agentv2.Sink by returning nil for every event.
func (NoopSink) Emit(_ context.Context, _ agentv2.Event) error { return nil }
