package goal

import (
	"context"
	"fmt"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// Orchestrator ties Resolver, Generator, Validator, and Launcher
// into a single entry point. It is the public face of the goal
// package — the CLI calls Orchestrate once and gets back a
// Result.
//
// Orchestrator is not safe for concurrent use; callers build a
// fresh Orchestrator per request.
type Orchestrator struct {
	// ProviderRegistry maps orchestrator names to v2 providers.
	// Required. Built once in app.AgentV2Providers.
	ProviderRegistry map[string]agentv2.Provider

	// Resolver is the multi-turn refinement driver. Required.
	Resolver *Resolver

	// Generator emits the workflow spec. Required.
	Generator *Generator

	// Validator runs structural + plan checks. Required.
	Validator *Validator

	// Launcher persists the spec and hands off to the use case.
	// Required.
	Launcher *Launcher

	// Healer is the auto self-heal phase. Optional — when
	// nil, the orchestrator emits StageHeal StatusSkipped and
	// proceeds straight to StageDone after the launch. The
	// CLI wires this up by default; tests that want a
	// pure-refine-generate-launch pipeline leave it nil.
	Healer *Healer

	// DaemonHealEnroller, when non-nil, hands the heal
	// job to the daemon (whose HealSupervisor runs the
	// heal in a separate goroutine, surviving goal
	// process exit). When the enroller returns an
	// error, the orchestrator falls back to the
	// in-process Healer. The CLI sets this when the
	// `agentflowd` socket is reachable.
	DaemonHealEnroller DaemonHealEnroller `json:"-"`

	// DefaultProvider is the orchestrator name used when
	// req.Provider is empty. Defaults to "pi" when unset.
	DefaultProvider string

	// Observer receives progress events as the orchestrator moves
	// through the refine → generate → launch → run pipeline. The
	// TUI subscribes here; the plain CLI path leaves it nil (a
	// Noop observer is used). The observer is invoked
	// synchronously from the orchestrator goroutine; the TUI
	// wraps it in a channel and dispatches via tea.Program.Send.
	Observer observer.Observer
}

// Orchestrate runs the full pipeline: refine the goal, generate
// the spec, validate it, launch the run. On a non-nil error the
// returned Result still carries whatever progress was made, so
// the CLI can show the user the partial spec.
//
// The function is intentionally linear: each phase is a small
// method call. Tests cover each phase in isolation; this method
// is the integration test.
func (o *Orchestrator) Orchestrate(ctx context.Context, req Request, turn ResolverTurn) (Result, error) {
	if o.ProviderRegistry == nil {
		return Result{}, fmt.Errorf("orchestrator: provider registry is required")
	}
	if strings.TrimSpace(req.Goal) == "" {
		return Result{}, fmt.Errorf("orchestrator: goal is required")
	}

	providerName := req.Provider
	if providerName == "" {
		providerName = o.DefaultProvider
	}
	if providerName == "" {
		providerName = "pi"
	}
	provider, ok := o.ProviderRegistry[providerName]
	if !ok {
		return Result{}, fmt.Errorf("orchestrator: unknown provider %q", providerName)
	}

	// Install a noop observer when the caller leaves the field
	// empty so the per-phase event sites can call it without
	// nil-checks.
	obs := o.Observer
	if obs == nil {
		obs = observer.Noop{}
	}
	emit := obs.Observe

	// Wire the chosen provider into the resolver and generator.
	o.Resolver.Provider = provider
	o.Resolver.Model = req.Model
	o.Resolver.MaxRounds = req.MaxRefineRounds
	o.Resolver.MaxQuestions = req.MaxRefineQuestions
	if req.System != "" {
		o.Resolver.System = req.System
	}
	o.Resolver.OnTurn = func(turnN int, kind, text string) {
		status := observer.StatusRunning
		label := fmt.Sprintf("turn %d", turnN)
		switch kind {
		case "ask":
			label += " asking"
		case "reply":
			label += " reply"
		case "converged":
			status = observer.StatusOK
			label = "converged"
		}
		// Detail is intentionally empty: the orchestrator's
		// chat text is forwarded to the timeline separately
		// via ChatMsg, so duplicating it here would render
		// the same content twice in the user's UI.
		emit(observer.Event{Stage: observer.StageRefine, Status: status, Label: label})
	}

	o.Generator.Provider = provider
	o.Generator.Model = req.Model
	o.Generator.MaxRetries = req.MaxGenerateRetries
	if req.System != "" {
		o.Generator.System = req.System
	}
	o.Generator.Validator = o.Validator
	o.Generator.OnAttempt = func(attempt int, status, errMsg string) {
		var s observer.Status
		switch status {
		case "running":
			s = observer.StatusRunning
		case "ok":
			s = observer.StatusOK
		case "error":
			s = observer.StatusError
		default:
			s = observer.Status(status)
		}
		emit(observer.Event{
			Stage:   observer.StageGenerate,
			Status:  s,
			Label:   fmt.Sprintf("attempt %d", attempt),
			Detail:  errMsg,
			Attempt: attempt,
		})
	}

	// Phase 1: refine. If turn is nil, the resolver is asked to
	// do a no-questions-asked refinement: it sends the goal and
	// expects the orchestrator to converge in one turn. Used by
	// the non-interactive CLI path.
	emit(observer.Event{Stage: observer.StageRefine, Status: observer.StatusRunning, Label: "start"})
	refined, turns, err := o.Resolver.Refine(ctx, req.Goal, req.Inputs, turn)
	if err != nil {
		emit(observer.Event{Stage: observer.StageError, Status: observer.StatusError, Label: "refine", Detail: err.Error()})
		return Result{}, fmt.Errorf("orchestrator: refine: %w", err)
	}
	emit(observer.Event{Stage: observer.StageRefine, Status: observer.StatusOK, Label: fmt.Sprintf("%d turns", turns)})

	// Phase 2: generate. The generator may retry on validation
	// failures, so we already wired it to use the validator.
	refinedJSON, err := marshalRefinedSummary(refined)
	if err != nil {
		emit(observer.Event{Stage: observer.StageError, Status: observer.StatusError, Label: "marshal", Detail: err.Error()})
		return Result{}, fmt.Errorf("orchestrator: marshal refined summary: %w", err)
	}
	emit(observer.Event{Stage: observer.StageGenerate, Status: observer.StatusRunning, Label: "start"})
	spec, genAttempts, err := o.Generator.Generate(ctx, refinedJSON)
	if err != nil {
		emit(observer.Event{Stage: observer.StageValidate, Status: observer.StatusError, Label: "failed", Detail: err.Error()})
		// Even on failure, propagate whatever spec the
		// generator last produced so the CLI can show the
		// user what was generated and what went wrong.
		res := Result{
			Refined:           refined,
			Spec:              spec,
			Turns:             turns,
			GenerateAttempts:  genAttempts,
		}
		if spec != nil {
			if y, yerr := coreworkflow.MarshalYAML(spec); yerr == nil {
				res.SpecYAML = y
			}
		}
		return res, fmt.Errorf("orchestrator: generate: %w", err)
	}
	emit(observer.Event{Stage: observer.StageGenerate, Status: observer.StatusOK, Label: fmt.Sprintf("%d attempts", genAttempts)})
	emit(observer.Event{Stage: observer.StageValidate, Status: observer.StatusOK, Label: "ok"})

	// Phase 3: launch. On dry-run the launcher writes the spec
	// but does not call the use case; we surface that to the
	// observer as "skipped" for the run phase.
	emit(observer.Event{Stage: observer.StageLaunch, Status: observer.StatusRunning, Label: "start"})
	res, launchErr := o.Launcher.Launch(ctx, req, spec, refined)
	// The launcher can return (RunResult, err) where err
	// wraps a node failure but the RunResult has a
	// meaningful Status. We treat that as healable:
	// emit StageLaunch OK with the error as detail and
	// let the heal phase below decide. Only bail hard
	// (StageError launch + early return) when no run
	// was created at all (e.g. worktree setup failure,
	// bad spec path, etc.).
	if launchErr != nil {
		detail := launchErr.Error()
		if res.RunID == "" {
			// Real launch failure: nothing to heal.
			emit(observer.Event{Stage: observer.StageError, Status: observer.StatusError, Label: "launch", Detail: detail})
			return res, fmt.Errorf("orchestrator: launch: %w", launchErr)
		}
		// Run was created; the launcher's error is
		// almost certainly a node failure that the
		// runtime returned via err alongside the
		// RunResult. Surface as launch OK with the
		// error as detail, and proceed to the heal
		// phase.
		emit(observer.Event{Stage: observer.StageLaunch, Status: observer.StatusOK, Label: res.RunID, Detail: detail})
	} else if req.DryRun {
		emit(observer.Event{Stage: observer.StageLaunch, Status: observer.StatusOK, Label: "dry-run"})
		emit(observer.Event{Stage: observer.StageRun, Status: observer.StatusSkipped, Label: "dry-run"})
	} else {
		emit(observer.Event{Stage: observer.StageLaunch, Status: observer.StatusOK, Label: res.RunID})
		emit(observer.Event{Stage: observer.StageRun, Status: observer.StatusRunning, Label: res.RunID})
	}
	res.Turns = turns
	res.GenerateAttempts = genAttempts

	// Enroll the heal job with the daemon (if available)
	// before any user-visible skip / fallback decision.
	// The daemon's HealSupervisor will pick it up when
	// the run finishes in a healable terminal state.
	// When the daemon is offline, the orchestrator
	// falls back to the in-process heal (below).
	if !req.DryRun && o.Healer != nil && req.MaxHealRounds >= 0 && res.RunID != "" {
		if o.DaemonHealEnroller != nil {
			if err := o.DaemonHealEnroller.EnrollHeal(req, &res); err == nil {
				// Daemon took the job; emit
				// StageHeal StatusSkipped with
				// the "supervised by daemon"
				// label and return. The daemon
				// owns the rest of the lifecycle.
				emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: "supervised by daemon"})
				emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
				return res, nil
			}
		}
	}

	// Phase 4: auto self-heal. Skipped on dry-run, when the
	// healer is not configured, when MaxHealRounds is
	// negative, or when the launch did not produce a real
	// run (RunID empty). Otherwise inspect the underlying
	// RunResult and either converge (StatusOK), exhaust the
	// budget (StageHeal StatusError), or skip (run already
	// succeeded).
	if req.DryRun {
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: "dry-run"})
		emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
		return res, nil
	}
	if o.Healer == nil || req.MaxHealRounds < 0 {
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: "disabled"})
		emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
		return res, nil
	}
	if res.RunID == "" {
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: "no run id"})
		emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
		return res, nil
	}
	if res.RunResult == nil || !isHealable(res.RunResult.Status) {
		// Run finished in RunSuccess or a state the healer
		// explicitly does not touch (e.g. RunCreated).
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: "not healable"})
		emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
		return res, nil
	}

	emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusRunning, Label: "start"})

	// Wire the healer's per-attempt events through the
	// orchestrator's emit closure. The healer runs on the
	// orchestrator's goroutine; the closure is invoked
	// synchronously.
	if o.Healer.OnAttempt == nil {
		o.Healer.OnAttempt = func(attempt int, status, errMsg string) {
			var s observer.Status
			switch status {
			case "running":
				s = observer.StatusRunning
			case "ok":
				s = observer.StatusOK
			case "error":
				s = observer.StatusError
			default:
				s = observer.Status(status)
			}
			emit(observer.Event{Stage: observer.StageHeal, Status: s, Label: fmt.Sprintf("attempt %d", attempt), Detail: errMsg, Attempt: attempt})
		}
	}
	if o.Healer.OnRound == nil {
		o.Healer.OnRound = func(round int, status, label string) {
			var s observer.Status
			switch status {
			case "running":
				s = observer.StatusRunning
			case "ok":
				s = observer.StatusOK
			case "error":
				s = observer.StatusError
			default:
				s = observer.Status(status)
			}
			emit(observer.Event{Stage: observer.StageHeal, Status: s, Label: fmt.Sprintf("round %d — %s", round, label)})
		}
	}
	if o.Healer.Launch == nil {
		o.Healer.Launch = o.Launcher.Launch
	}
	if o.Healer.Validator == nil {
		o.Healer.Validator = o.Validator
	}
	if o.Healer.Provider == nil {
		o.Healer.Provider = provider
	}
	if o.Healer.Model == "" {
		o.Healer.Model = req.Model
	}

	prior := &HealContext{
		PriorSpec:      spec,
		PriorSpecYAML:  res.SpecYAML,
		PriorSpecPath:  res.SpecPath,
		PriorRefined:   refined,
		PriorRunID:     res.RunID,
		PriorRunDir:    res.RunDir,
		PriorRunResult: *res.RunResult,
		Goal:           req.Goal,
	}
	healOut, err := o.Healer.Heal(ctx, req, prior)
	res.HealAttempts = healOut.Rounds
	if err != nil {
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusError, Label: "exhausted", Detail: err.Error()})
		emit(observer.Event{Stage: observer.StageError, Status: observer.StatusError, Label: "heal", Detail: err.Error()})
		return res, fmt.Errorf("orchestrator: heal: %w", err)
	}
	if healOut.Skipped {
		// Should be unreachable: chooseStrategy already
		// short-circuited for the not-healable branches
		// before we got here, but keep a defensive
		// acknowledgement.
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusSkipped, Label: healOut.SkipReason})
	} else if healOut.Status == corerun.RunSuccess {
		// Heal converged. Update Result to reflect the
		// final successful run (the healer's
		// fixAndRerun strategy produces a new
		// RunID/RunDir; fixAndResume reuses the
		// original).
		if healOut.Spec != nil {
			res.Spec = healOut.Spec
		}
		if healOut.SpecYAML != "" {
			res.SpecYAML = healOut.SpecYAML
		}
		if healOut.SpecPath != "" {
			res.SpecPath = healOut.SpecPath
		}
		if healOut.RunID != "" {
			res.RunID = healOut.RunID
		}
		if healOut.RunDir != "" {
			res.RunDir = healOut.RunDir
		}
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusOK, Label: fmt.Sprintf("fixed after %d rounds", healOut.Rounds)})
	} else {
		// Heal ran but the latest relaunch is still in
		// a non-success state. Surface as a heal
		// failure; the run is still on disk and can be
		// re-driven via the daemon.
		detail := healOut.FailureReason
		if detail == "" {
			detail = fmt.Sprintf("last status %s", healOut.Status)
		}
		// Prefer the structured LastHealDetail (heuristics +
		// last error + suggested blockers) when the healer
		// computed one. Falls back to the bare FailureReason
		// for backwards compat with runs whose heal exited
		// before the heuristic path was wired in.
		stageDetail := healOut.LastHealDetail
		if stageDetail == "" {
			stageDetail = detail
		}
		emit(observer.Event{Stage: observer.StageHeal, Status: observer.StatusError, Label: "did not converge", Detail: stageDetail})
		emit(observer.Event{Stage: observer.StageError, Status: observer.StatusError, Label: "heal", Detail: stageDetail})
		return res, fmt.Errorf("orchestrator: heal: %s", detail)
	}

	emit(observer.Event{Stage: observer.StageDone, Status: observer.StatusOK, Label: res.RunID})
	return res, nil
}

// marshalRefinedSummary serializes the refined summary to a
// compact JSON object suitable for the generator's first prompt.
func marshalRefinedSummary(s *corerun.RefinedSummary) (string, error) {
	if s == nil {
		return "{}", nil
	}
	// Round-trip through map[string]any so the JSON keys match
	// what the generator's prompt expects (title, slug, scope,
	// assumptions, acceptance_criteria).
	payload := map[string]any{
		"title":               s.Title,
		"slug":                s.Slug,
		"scope":               s.Scope,
		"assumptions":         s.Assumptions,
		"acceptance_criteria": s.AcceptanceCriteria,
	}
	return marshalJSON(payload)
}

// marshalJSON is a tiny indirection so tests can swap the
// encoder. Production uses encoding/json directly.
var marshalJSON = defaultMarshalJSON

// DefaultProviderName returns the orchestrator's default
// provider name. Convenience for tests and CLI plumbing.
func DefaultProviderName() string { return "pi" }

// ErrEmptyGoal is returned by Orchestrate when the goal is
// empty or whitespace-only. Exposed so callers can distinguish
// it from generic errors.
var ErrEmptyGoal = fmt.Errorf("goal is empty")

// Suppress unused import warnings on toolchains that strip
// unused imports differently.
var _ = corerun.SourceGoal
