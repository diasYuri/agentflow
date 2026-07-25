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
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	"github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

// Request is the top-level input to the orchestrator. It carries
// the raw goal, the orchestrator provider, the desired output dir,
// and knobs that govern the multi-turn loop and the generator's
// retry policy.
type Request struct {
	Workspace coreworkspace.Context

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

	// MaxRefineQuestions caps the number of user-visible questions
	// the resolver is allowed to ask. Zero means the package
	// default (1). Once the cap is reached, follow-up "questions"
	// are silenced and treated as a continue signal so the LLM is
	// forced to converge. Negative disables the cap (useful for
	// tests that drive a long multi-turn conversation).
	MaxRefineQuestions int

	// MaxGenerateRetries caps the number of generator retries
	// after a validation failure. Zero means the package default
	// (3). Negative disables the cap.
	MaxGenerateRetries int

	// MaxHealRounds caps the number of self-heal rounds the
	// orchestrator runs after a failed run. Zero means the
	// package default (2). Negative disables the healer
	// entirely — the orchestrator emits StageHeal StatusSkipped
	// and returns without re-launching. The healer is a
	// separate phase from the resolver/generator; it does not
	// invoke the user-facing multi-turn refinement loop.
	MaxHealRounds int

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

	// HealAttempts is the number of self-heal rounds the
	// orchestrator ran. Zero when the run succeeded on the
	// first launch or the healer was disabled
	// (req.MaxHealRounds < 0). The CLI prints this in the
	// success line and the TUI surfaces it in the result
	// card.
	HealAttempts int

	// RunResult is the underlying runtime RunResult from the
	// LAST launch (the initial one or, if the healer fired,
	// the healer's re-launch). Nil on DryRun. The orchestrator
	// uses it to inspect the terminal Status, PauseReason, and
	// Summary so the healer can pick the right strategy.
	// Exposed on the public Result so the CLI can show
	// FailureReason in the failure path.
	RunResult *runworkflow.RunResult
}

// HealContext is the healer's input. It carries everything
// the healer needs to either fix the spec or talk to the
// daemon, without re-reading the prior Result. The
// orchestrator builds it from the post-launch Result and
// passes it to Healer.Heal.
type HealContext struct {
	// PriorSpec is the spec that the failed run was using.
	// Always non-nil.
	PriorSpec *workflow.WorkflowSpec

	// PriorSpecYAML is the YAML the launcher wrote to disk
	// for the prior run. The healer inlines it into the
	// first prompt so the LLM sees the exact text the
	// runtime saw.
	PriorSpecYAML string

	// PriorSpecPath is the absolute path of the YAML file
	// on disk. Empty when the run was a DryRun that failed
	// (no file was written).
	PriorSpecPath string

	// PriorRefined is the refined goal summary from the
	// refine phase. The healer inlines it into the prompt
	// so the LLM does not lose context about the original
	// goal.
	PriorRefined *run.RefinedSummary

	// PriorRunID is the run id the prior launcher returned.
	// Empty on DryRun.
	PriorRunID string

	// PriorRunDir is the run directory of the prior run.
	// The healer inspects it for checkpoint.json to decide
	// between fixAndResume and fixAndRerun.
	PriorRunDir string

	// PriorRunResult is the underlying RunResult the
	// launcher received from the use case. Status,
	// PauseReason, and Summary drive the strategy table.
	PriorRunResult runworkflow.RunResult

	// Goal is the original free-form goal text. Inlined
	// into the heal prompt as a refresher.
	Goal string

	// PriorFailure é o snapshot estruturado da falha do
	// run anterior, extraído de events.jsonl + spec. Usado
	// pelo heal prompt para dar à LLM visibilidade sobre
	// O QUE falhou dentro do nó, não só o erro resumido.
	// É opcional: nil se events.jsonl não puder ser lido
	// ou se o run terminou em sucesso (no-op para o
	// healer).
	PriorFailure *PriorFailure
}

// PriorFailure é o resumo estruturado da falha do run
// anterior. Construído em `buildPriorFailure` (healer.go)
// a partir de `<runDir>/events.jsonl` + o `PriorSpec`. Os
// campos são projetados para serem serializados diretamente
// no heal prompt: cada campo vira uma seção do bloco
// "Failure context:" que o LLM lê.
type PriorFailure struct {
	// Heuristics é a lista de hints textuais pré-computados
	// em Go ("provider-side", "bash-side", "spec-side")
	// que a LLM deve raciocinar contra. Cada hint é uma
	// linha curta com semântica de dica (não de instrução).
	Heuristics []string

	// FailedNodes é um entry por nó com status não-success
	// (Failed / Timeout / Cancelled). Inclui o command /
	// prompt / working_dir / env do spec, stderr / exit code
	// do run, e os eventos recentes.
	FailedNodes []FailedNodeSummary

	// SuggestedStrategy é "fix_spec" (LLM conserta a spec)
	// ou "return_with_blockers" (LLM retorna a spec inalterada
	// com a lista `blockers` preenchida). Pré-computado em Go
	// via heurística sobre o event log.
	SuggestedStrategy string

	// SuggestedBlockers é uma lista de strings para usar no
	// campo `blockers` se `SuggestedStrategy ==
	// "return_with_blockers"`. Vazio caso contrário.
	SuggestedBlockers []string
}

// FailedNodeSummary é o resumo de um nó que terminou em
// estado não-success. Os campos `Command`, `Prompt`,
// `WorkingDir`, `Env` vêm do spec (PriorSpec.Nodes[i]);
// `Error`, `Stderr`, `Stdout`, `ExitCode`, `Attempts`
// vêm do summary (PriorRunResult.Summary.Nodes[i]);
// `EventCounts` e `RecentEvents` vêm de events.jsonl
// (filtrado por NodeID).
type FailedNodeSummary struct {
	NodeID   string
	Kind     string
	Status   string
	Provider string
	Model    string

	Error    string
	Stderr   string
	Stdout   string
	ExitCode *int

	// Do spec: o que o LLM precisa ver para entender o que
	// estava sendo executado.
	Command    string
	Prompt     string
	WorkingDir string
	Env        map[string]string

	// Contagem por event type. "agent.process_restart" → 3
	// é o sinal primário de provider-side failure.
	EventCounts map[string]int

	// Lista de eventos recentes para este nó (capped,
	// last-N). Fornece contexto de sequência: ex. três
	// restarts antes do node.failed.
	RecentEvents []RecentEvent
}

// RecentEvent é um único evento do events.jsonl, serializado
// para inclusão no prompt. Mantém só `Type`, `Timestamp`, e
// `Data` (map[string]any porque o `Data` dos eventos tem
// shapes muito diferentes — `agent.process_restart` carrega
// {provider, restart, max_process_restarts}, `node.bash.warning`
// carrega {warning, command, shell, working_dir}).
type RecentEvent struct {
	Type      string
	Timestamp string // RFC3339
	NodeID    string
	Data      map[string]any
}

// HealOutcome is the healer's return value. It mirrors
// Result for the healer's own launch (a successful heal
// produces a new Spec/SpecYAML/SpecPath/RunID) plus a few
// heal-specific fields (Rounds, Skipped, SkipReason,
// FailureReason). The orchestrator copies relevant fields
// into the public Result and emits the terminal StageHeal
// event based on Status.
type HealOutcome struct {
	// Spec is the new spec the healer produced and re-launched.
	// Nil when the strategy was noop (RunSuccess /
	// RunWaitingApproval).
	Spec *workflow.WorkflowSpec

	// SpecYAML, SpecPath, RunID, RunDir mirror the launcher's
	// Result fields for the healer's relaunch.
	SpecYAML string
	SpecPath string
	RunID    string
	RunDir   string

	// Rounds is the number of heal rounds the healer ran.
	// Zero when the strategy was noop.
	Rounds int

	// Status is the terminal Status of the LAST run the
	// healer drove. RunSuccess means the heal converged;
	// any other value means the healer did not converge
	// (and the orchestrator surfaces a StageHeal StatusError
	// followed by StageError on the public Result).
	Status run.RunStatus

	// Skipped is true when the healer chose not to fire
	// (RunSuccess / RunWaitingApproval). The orchestrator
	// can use this to skip emitting a heal-failure event
	// when the prior run was actually successful.
	Skipped bool

	// SkipReason is a short human-readable string describing
	// why the healer skipped. Empty when the healer fired.
	SkipReason string

	// FailureReason is a human-readable string describing
	// why the heal did not converge. Populated when
	// Status != RunSuccess and the healer gave up (budget
	// exhausted or non-fixable error).
	FailureReason string

	// LastHealDetail is a structured, multi-line summary
	// of the heal's last round: heuristics detected, the
	// last failure reason, and any suggested blockers. The
	// orchestrator carries this in the StageHeal StatusError
	// event so the TUI can show "what the LLM knew about
	// the failure" instead of a generic "heal budget
	// exhausted". Computed by the healer's last round via
	// formatHealDetail (orchestrator.go); empty when the
	// healer did not converge with a structured detail.
	LastHealDetail string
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

// DaemonHealEnroller is the bridge between the orchestrator
// and the daemon's heal queue. When the orchestrator has
// finished the launch phase, it calls EnrollHeal; the
// implementation writes the on-disk marker and POSTs the
// job to the daemon. Returning a non-nil error tells the
// orchestrator to fall back to the in-process Healer
// (the daemon is offline or the registration failed).
type DaemonHealEnroller interface {
	EnrollHeal(req Request, res *Result) error
}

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
