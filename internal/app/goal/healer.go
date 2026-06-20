package goal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/app/goal/observer"
	"github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
	"gopkg.in/yaml.v3"
)

// HealDaemonResumeResponse is the response shape the
// healer needs from a ResumeWorkflow call. The healer
// does not need the full daemon.ResumeWorkflowResponse
// struct (which would import-cycle this package against
// the daemon package); it only cares about whether the
// resume succeeded.
type HealDaemonResumeResponse struct {
	OK bool
}

// HealDaemonCancelResponse mirrors HealDaemonResumeResponse
// for the CancelWorkflow path.
type HealDaemonCancelResponse struct {
	OK bool
}

// HealDaemonStatusResponse is the small subset of
// WorkflowStatus the healer reads. The healer's
// waitCircuitAndResume strategy polls for the circuit
// to close; it needs the run's Status and PauseReason
// and nothing else.
type HealDaemonStatusResponse struct {
	ID          string
	Status      run.RunStatus
	PauseReason string
}

// GoalHealerDaemonClient is the narrow surface of the
// daemon the healer uses. It is intentionally a separate
// interface from the broad `workflowDaemonClient` in the
// CLI package so the orchestrator stays decoupled from
// the daemon — only the healer holds a daemon client.
// The three methods are the ones the healer's
// pause-vs-fail dispatch table needs. RetryNode and
// RerunPartial are NOT in this cut; they would be
// client-side shims only, no server change.
//
// The interface deliberately uses local response types
// (HealDaemon*) instead of daemon.* responses to avoid
// an import cycle: the daemon package imports goal
// (for the heal supervisor), so goal cannot import
// daemon. The thin adapter in the daemon package
// (internal/daemon/heal_supervisor.go) wraps the real
// daemon.Client and returns these local types.
type GoalHealerDaemonClient interface {
	ResumeWorkflow(ctx context.Context, runID string) (HealDaemonResumeResponse, error)
	CancelWorkflow(ctx context.Context, runID string) (HealDaemonCancelResponse, error)
	WorkflowStatus(ctx context.Context, runID string) (HealDaemonStatusResponse, error)
}

// Healer is the orchestrator's auto self-heal phase. It
// observes the failure context of a prior run (RunFailed /
// RunPaused / RunCancelled) and either re-launches with a
// fixed spec (driven by the LLM) or talks to the daemon to
// recover paused runs whose state is environmental (circuit
// breaker open, worktree merge conflict). The healer is
// never interactive: it does not ask the user questions and
// does not invoke the resolver's multi-turn refinement loop.
//
// Healer is not safe for concurrent use.
type Healer struct {
	// Provider is the v2 agent provider used to emit the
	// corrected spec. Required.
	Provider agentv2.Provider

	// Model is the model name forwarded to the provider. Empty
	// means "provider default".
	Model string

	// System is the system prompt. When empty,
	// healerSystemPrompt is used.
	System string

	// MaxRounds caps the number of heal rounds. Zero means
	// defaultMaxHealRounds (2). Negative disables the healer
	// — the orchestrator should not even call Heal in that
	// case, but Heal returns Skipped as a defensive guard.
	MaxRounds int

	// Validator runs the existing goal validator on the
	// healed spec before re-launching. Required.
	Validator *Validator

	// Sink is the agentv2.Sink that receives streaming
	// events. When nil, NoopSink is used.
	Sink agentv2.Sink

	// Daemon is the narrow daemon client the healer uses
	// for pause/fail dispatch. Optional — when nil, the
	// healer can still drive fixAndResume / fixAndRerun
	// strategies; the waitCircuitAndResume and
	// abortWorktreeAndRerun strategies will return an
	// error.
	Daemon GoalHealerDaemonClient

	// OnAttempt, when non-nil, is invoked at three points
	// per attempt: "running" at the start, "error" when
	// validation or JSON parse fails (errMsg carries the
	// report), "ok" when the attempt succeeds. Mirrors
	// Generator.OnAttempt.
	OnAttempt func(attempt int, status, errMsg string)

	// OnRound, when non-nil, is invoked once per heal
	// round: "running" on round start with the strategy
	// label, "ok" on a successful relaunch, "error" on a
	// round that did not converge. Mirrors the orchestrator
	// phase events.
	OnRound func(round int, status, label string)

	// Launch is the relauncher the healer calls. Required
	// (in production, the orchestrator wires Launcher.Launch;
	// tests can supply a stub).
	Launch func(ctx context.Context, req Request, spec *coreworkflow.WorkflowSpec, refined *run.RefinedSummary) (Result, error)

	// Now returns the current time. Used for test
	// determinism in the circuit-wait poll. Defaults to
	// time.Now.
	Now func() time.Time

	// CircuitPollInterval is how often to poll the daemon
	// for the run's status while waiting for an unhealthy
	// circuit to close. Defaults to 3s. Tests override to
	// zero or a small duration.
	CircuitPollInterval time.Duration

	// CircuitWaitTimeout caps the wait for an unhealthy
	// circuit to close. Defaults to 30s. Tests override to
	// zero to skip the wait.
	CircuitWaitTimeout time.Duration
}

// maxHealQuestions is the constant cap on user questions
// the healer allows. It is always zero — the healer is a
// fully automatic phase and mirrors the resolver's "no
// questions on healed rounds" rule.
const maxHealQuestions = 0

// healStrategy is the per-prior-state dispatch key. The
// chooseStrategy method maps a prior RunResult to one of
// these values; the switch in runRound dispatches.
type healStrategy int

const (
	strategyNoop healStrategy = iota
	strategyFixAndResume
	strategyFixAndRerun
	strategyWaitCircuitAndResume
	strategyAbortWorktreeAndRerun
)

func (s healStrategy) String() string {
	switch s {
	case strategyNoop:
		return "noop"
	case strategyFixAndResume:
		return "fix-and-resume"
	case strategyFixAndRerun:
		return "fix-and-rerun"
	case strategyWaitCircuitAndResume:
		return "wait-circuit-and-resume"
	case strategyAbortWorktreeAndRerun:
		return "abort-worktree-and-rerun"
	default:
		return fmt.Sprintf("strategy(%d)", int(s))
	}
}

// isHealable reports whether the prior terminal status
// admits a heal round. RunSuccess never heals; per-node
// continue_on_error does not on its own (the run finishes
// in some terminal state and we go from there).
func isHealable(status run.RunStatus) bool {
	switch status {
	case run.RunFailed, run.RunPaused, run.RunCancelled, run.RunWaitingApproval:
		return true
	default:
		return false
	}
}

// chooseStrategy is the single source of truth for the
// dispatch table. It returns the strategy to use for a
// given prior run state. RunSuccess and RunWaitingApproval
// both return strategyNoop with a SkipReason.
func (h *Healer) chooseStrategy(prior *HealContext) (healStrategy, string) {
	switch prior.PriorRunResult.Status {
	case run.RunSuccess:
		return strategyNoop, "run already succeeded"
	case run.RunWaitingApproval:
		return strategyNoop, "approval required"
	case run.RunFailed:
		if h.hasCheckpoint(prior.PriorRunDir) {
			return strategyFixAndResume, ""
		}
		return strategyFixAndRerun, ""
	case run.RunPaused:
		switch prior.PriorRunResult.PauseReason {
		case run.PauseReasonUnhealthyProvider:
			return strategyWaitCircuitAndResume, ""
		case run.PauseReasonWorktreeMerge:
			return strategyAbortWorktreeAndRerun, ""
		default:
			// manual / pause_when_fail — fix the spec
			// and resume from the checkpoint.
			return strategyFixAndResume, ""
		}
	case run.RunCancelled:
		return strategyFixAndRerun, ""
	default:
		return strategyNoop, fmt.Sprintf("non-healable status %q", prior.PriorRunResult.Status)
	}
}

// hasCheckpoint reports whether the run directory contains
// a checkpoint.json. The runtime's finalization clears the
// checkpoint on terminal failure (execution_finalization.go
// in core/runtime/handlers), so the absence of a checkpoint
// distinguishes "fix and resume" from "fix and rerun".
func (h *Healer) hasCheckpoint(runDir string) bool {
	if runDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(runDir, "checkpoint.json"))
	return err == nil
}

// Heal is the entry point. It inspects the prior run's
// terminal state, picks a strategy, and runs up to
// MaxRounds rounds of fix-and-relaunch. The result describes
// the LAST run the healer drove; Status == RunSuccess means
// the heal converged.
//
// When MaxRounds < 0 the healer returns immediately with
// Skipped=true (defensive — the orchestrator should not
// have called us). When the chosen strategy is noop (run
// already succeeded, or approval is required), the healer
// returns Skipped with the SkipReason and does not call the
// LLM or the daemon.
func (h *Healer) Heal(ctx context.Context, req Request, prior *HealContext) (HealOutcome, error) {
	if h == nil {
		return HealOutcome{Skipped: true, SkipReason: "healer not configured"}, nil
	}
	if prior == nil {
		return HealOutcome{Skipped: true, SkipReason: "no prior context"}, nil
	}
	if h.Provider == nil {
		return HealOutcome{Skipped: true, SkipReason: "no provider"}, nil
	}
	maxRounds := h.MaxRounds
	if maxRounds == 0 {
		maxRounds = defaultMaxHealRounds
	}
	if maxRounds < 0 {
		return HealOutcome{Skipped: true, SkipReason: "healer disabled"}, nil
	}
	if h.Launch == nil {
		return HealOutcome{}, fmt.Errorf("healer: Launch callback is required")
	}

	strategy, skipReason := h.chooseStrategy(prior)
	if strategy == strategyNoop {
		return HealOutcome{
			Skipped:    true,
			SkipReason: skipReason,
			Status:     prior.PriorRunResult.Status,
		}, nil
	}

	now := h.Now
	if now == nil {
		now = time.Now
	}
	pollInterval := h.CircuitPollInterval
	if pollInterval == 0 {
		pollInterval = 3 * time.Second
	}
	waitTimeout := h.CircuitWaitTimeout
	if waitTimeout == 0 {
		waitTimeout = 30 * time.Second
	}

	current := prior
	round := 0
	var lastOutcome HealOutcome
	for round < maxRounds {
		round++
		if h.OnRound != nil {
			h.OnRound(round, "running", strategy.String())
		}
		out, err := h.runRound(ctx, req, current, strategy, round, now, pollInterval, waitTimeout)
		if err != nil {
			// Round failed (provider error, daemon
			// error, validator-still-fails after the
			// in-round retries). Continue the outer
			// loop with whatever partial state we
			// have — the in-round retry budget was
			// per-round, so a fresh round can re-prompt
			// the LLM. The outer budget still caps us.
			if h.OnRound != nil {
				h.OnRound(round, "error", err.Error())
			}
			lastOutcome = out
			lastOutcome.Rounds = round
			lastOutcome.FailureReason = err.Error()
			// Update LastHealDetail so the orchestrator
			// can surface "what the LLM knew" to the
			// TUI even when the heal is still in
			// progress.
			lastOutcome.LastHealDetail = formatHealDetail(current.PriorFailure, err.Error(), round)
			// Always continue. Even when no spec was
			// produced, the next round gets a fresh
			// in-round retry budget and a fresh
			// session, so it has a real chance to
			// converge.
			continue
		}
		lastOutcome = out
		lastOutcome.Rounds = round
		if out.Status == run.RunSuccess || out.Status == run.RunRunning {
			// RunRunning is a valid success for the
			// wait-circuit strategy: the daemon resumed
			// the run, the orchestrator can poll the
			// final status separately. We treat it as
			// "converged" so the loop exits cleanly.
			if h.OnRound != nil {
				h.OnRound(round, "ok", fmt.Sprintf("status %s, new runID %s", out.Status, out.RunID))
			}
			out.Rounds = round
			return out, nil
		}
		// Round did not converge (still non-success).
		// Inspect the new terminal state and pick the
		// strategy for the next round.
		if h.OnRound != nil {
			h.OnRound(round, "error", fmt.Sprintf("status %s", out.Status))
		}
		current = h.contextForNextRound(current, out, nil)
		strategy, _ = h.chooseStrategy(current)
	}
	// Budget exhausted.
	lastOutcome.FailureReason = fmt.Sprintf("heal budget exhausted after %d rounds: last status %s", round, lastOutcome.Status)
	lastOutcome.LastHealDetail = formatHealDetail(current.PriorFailure, lastOutcome.FailureReason, round)
	return lastOutcome, fmt.Errorf("healer: %s", lastOutcome.FailureReason)
}

// formatHealDetail builds a multi-line human-readable
// summary of the heal's state for the TUI. Includes the
// heuristics detected (provider-side, bash-side, etc.),
// the last failure reason, and any suggested blockers.
// Empty string if there is nothing useful to say (e.g. a
// successful heal or a nil PriorFailure).
func formatHealDetail(prior *PriorFailure, lastErr string, round int) string {
	if prior == nil && lastErr == "" {
		return ""
	}
	var b strings.Builder
	if prior != nil {
		if len(prior.Heuristics) > 0 {
			fmt.Fprintf(&b, "heuristics: %s", strings.Join(prior.Heuristics, ", "))
		}
		if prior.SuggestedStrategy != "" {
			if b.Len() > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "suggested: %s", prior.SuggestedStrategy)
		}
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "round: %d", round)
		if len(prior.SuggestedBlockers) > 0 {
			fmt.Fprintf(&b, "; blockers: %s", strings.Join(prior.SuggestedBlockers, " | "))
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
	}
	if lastErr != "" {
		fmt.Fprintf(&b, "last error: %s", truncateHealDetail(lastErr, 256))
	}
	return strings.TrimRight(b.String(), "\n")
}

// truncateHealDetail clips a string to max bytes for
// safe inclusion in the TUI's StageHeal event Detail.
func truncateHealDetail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// runRound is one heal iteration. It picks the strategy
// implementation, drives the LLM (if the strategy needs a
// new spec), and calls Launch to re-run. The returned
// outcome mirrors the launcher's Result; the orchestrator
// reads Status to decide whether to keep going.
func (h *Healer) runRound(
	ctx context.Context,
	req Request,
	prior *HealContext,
	strategy healStrategy,
	round int,
	now func() time.Time,
	pollInterval, waitTimeout time.Duration,
) (HealOutcome, error) {
	switch strategy {
	case strategyFixAndResume, strategyFixAndRerun, strategyAbortWorktreeAndRerun:
		// abortWorktreeAndRerun starts by cancelling the
		// prior worktree-conflict run. We do that before
		// asking the LLM, so the LLM can see a clean
		// state in the failure context (we still pass
		// the original prior.PriorRunResult in the
		// prompt — the prompt describes the failure, the
		// daemon call is operational).
		if strategy == strategyAbortWorktreeAndRerun {
			if h.Daemon == nil {
				return HealOutcome{}, fmt.Errorf("healer: abort-worktree strategy needs a Daemon client")
			}
			if _, err := h.Daemon.CancelWorkflow(ctx, prior.PriorRunID); err != nil {
				return HealOutcome{}, fmt.Errorf("healer: cancel prior run: %w", err)
			}
		}
		// Ask the LLM for a fixed spec. Reuse the
		// generator's full-spec OutputSchema.
		spec, err := h.askLLMForFix(ctx, req, prior, round)
		if err != nil {
			return HealOutcome{}, err
		}
		// Re-launch. fixAndResume reuses the prior
		// RunID; the others get a fresh RunID.
		launchReq := req
		if strategy == strategyFixAndResume {
			launchReq.RunID = prior.PriorRunID
		} else {
			launchReq.RunID = ""
		}
		res, err := h.Launch(ctx, launchReq, spec, prior.PriorRefined)
		if err != nil {
			return HealOutcome{Spec: spec}, err
		}
		// Mirror Result into HealOutcome.
		var status run.RunStatus
		if res.RunResult != nil {
			status = res.RunResult.Status
		}
		return HealOutcome{
			Spec:     spec,
			SpecYAML: res.SpecYAML,
			SpecPath: res.SpecPath,
			RunID:    res.RunID,
			RunDir:   res.RunDir,
			Status:   status,
		}, nil

	case strategyWaitCircuitAndResume:
		if h.Daemon == nil {
			return HealOutcome{}, fmt.Errorf("healer: wait-circuit strategy needs a Daemon client")
		}
		// Poll the daemon until the run is no longer
		// paused for unhealthy-provider, then resume.
		// The spec is unchanged.
		deadline := now().Add(waitTimeout)
		for {
			if now().After(deadline) {
				return HealOutcome{}, fmt.Errorf("healer: timed out waiting for circuit to close after %s", waitTimeout)
			}
			status, err := h.Daemon.WorkflowStatus(ctx, prior.PriorRunID)
			if err != nil {
				return HealOutcome{}, fmt.Errorf("healer: poll workflow status: %w", err)
			}
			if status.PauseReason != string(run.PauseReasonUnhealthyProvider) {
				break
			}
			select {
			case <-ctx.Done():
				return HealOutcome{}, ctx.Err()
			case <-time.After(pollInterval):
			}
		}
		if _, err := h.Daemon.ResumeWorkflow(ctx, prior.PriorRunID); err != nil {
			return HealOutcome{}, fmt.Errorf("healer: resume workflow: %w", err)
		}
		// We don't block on the resumed run — the
		// orchestrator can poll the daemon for the
		// final status. For the heal outcome, report
		// RunRunning and let the next round decide.
		return HealOutcome{
			Status: run.RunRunning,
		}, nil

	default:
		return HealOutcome{}, fmt.Errorf("healer: unsupported strategy %q", strategy)
	}
}

// askLLMForFix mirrors Generator.Generate's loop: a session
// is fresh between rounds, the first prompt carries the
// failure context + prior spec, retries are session-continued
// and use healerRetryPrompt. The loop is bounded by a
// small in-round retry budget (1, like the generator) so
// a flapping LLM does not blow up the outer rounds budget.
func (h *Healer) askLLMForFix(
	ctx context.Context,
	req Request,
	prior *HealContext,
	round int,
) (*coreworkflow.WorkflowSpec, error) {
	if h.Provider == nil {
		return nil, fmt.Errorf("healer: provider is required")
	}
	if h.Validator == nil {
		return nil, fmt.Errorf("healer: validator is required")
	}

	sink := h.Sink
	if sink == nil {
		sink = NoopSink{}
	}
	system := h.System
	if system == "" {
		system = healerSystemPrompt
	}

	// Within a round, retry the LLM up to 3 times for
	// parse/validation failures, mirroring the generator's
	// pattern. The outer round budget (MaxRounds) bounds
	// how many new specs we re-launch.
	const inRoundRetries = 3

	var session *agentv2.Session
	var lastRaw string
	var lastValidation string

	for attempt := 1; attempt <= inRoundRetries; attempt++ {
		if h.OnAttempt != nil {
			h.OnAttempt(attempt, "running", "")
		}
		var prompt, continuePrompt string
		if attempt == 1 {
			prompt = healerFirstPrompt(prior)
		} else {
			continuePrompt = healerRetryPrompt(lastRaw, lastValidation)
		}
		agentReq := agentv2.Request{
			Provider:       h.ProviderName(),
			Model:          h.Model,
			System:         system,
			Prompt:         prompt,
			ContinuePrompt: continuePrompt,
			OutputSchema:   generatorOutputSchema(),
			Session:        session,
			MaxRetries:     1,
		}
		result, err := h.Provider.RunV2(ctx, agentReq, sink)
		if err != nil {
			if h.OnAttempt != nil {
				h.OnAttempt(attempt, "error", err.Error())
			}
			return nil, fmt.Errorf("healer: provider call failed on round %d attempt %d: %w", round, attempt, err)
		}
		if result.Session != nil {
			session = result.Session
		}
		rawJSON, err := extractJSON(result)
		if err != nil {
			lastValidation = "could not parse JSON: " + err.Error()
			lastRaw = result.Text
			if h.OnAttempt != nil {
				h.OnAttempt(attempt, "error", lastValidation)
			}
			continue
		}
		lastRaw = rawJSON
		spec, err := parseSpecFromJSON(rawJSON)
		if err != nil {
			lastValidation = "could not decode workflow.Spec: " + err.Error()
			if h.OnAttempt != nil {
				h.OnAttempt(attempt, "error", lastValidation)
			}
			continue
		}
		stripV2FieldsForV1(spec)
		report, vErr := h.Validator.Validate(spec)
		if vErr != nil {
			return spec, fmt.Errorf("healer: validator internal error: %w", vErr)
		}
		if report != "" {
			lastValidation = report
			if h.OnAttempt != nil {
				h.OnAttempt(attempt, "error", report)
			}
			continue
		}
		if h.OnAttempt != nil {
			h.OnAttempt(attempt, "ok", "")
		}
		return spec, nil
	}
	return nil, fmt.Errorf("healer: failed to obtain a valid spec after %d attempts: %s", inRoundRetries, lastValidation)
}

// contextForNextRound builds a HealContext for the next
// heal round from the previous outcome. When the previous
// round produced a fresh Spec (the relaunch ran), we use
// that spec's YAML for the next round's prior. When the
// previous round errored without a relaunch, we keep the
// original prior context and record the errMsg in the
// failure context for the next prompt.
func (h *Healer) contextForNextRound(prior *HealContext, out HealOutcome, err error) *HealContext {
	next := *prior
	if out.SpecYAML != "" {
		next.PriorSpecYAML = out.SpecYAML
	}
	if out.SpecPath != "" {
		next.PriorSpecPath = out.SpecPath
	}
	if out.Spec != nil {
		next.PriorSpec = out.Spec
	}
	if out.RunID != "" {
		next.PriorRunID = out.RunID
	}
	if out.RunDir != "" {
		next.PriorRunDir = out.RunDir
	}
	// Update the prior RunResult we feed into the
	// next-prompt failure context. If the relaunch ran,
	// the new outcome IS the prior result; otherwise keep
	// the original and let the next prompt see the
	// accumulated failure.
	if err == nil && out.Status != "" {
		next.PriorRunResult = runworkflow.RunResult{
			RunID:         out.RunID,
			RunDir:        out.RunDir,
			Status:        out.Status,
			FailureReason: out.FailureReason,
		}
	}
	return &next
}

// ProviderName is a stable tag for agentv2.Request.Provider.
// "goal-healer" mirrors the resolver/generator tags.
func (h *Healer) ProviderName() string { return "goal-healer" }

// isHealableForRequest is a convenience for the orchestrator
// to short-circuit before constructing a Healer. Wraps
// isHealable.
func isHealableForRequest(status run.RunStatus) bool { return isHealable(status) }

// observerStatusForRunStatus is the inverse mapping the
// orchestrator uses to emit the right Status on the final
// StageHeal event.
func observerStatusForRunStatus(s run.RunStatus) observer.Status {
	switch s {
	case run.RunSuccess:
		return observer.StatusOK
	case run.RunFailed, run.RunCancelled, run.RunPaused, run.RunWaitingApproval:
		return observer.StatusError
	default:
		return observer.StatusRunning
	}
}

// HealContextFromRunDir rebuilds a HealContext from a
// completed (or failed) run's directory. The daemon's
// HealSupervisor calls this when it picks up a pending
// `heal.json` marker; the resulting context has the prior
// spec, prior YAML, prior RunID/RunDir, and prior RunResult
// populated so the healer can re-launch the workflow from
// where it stopped.
//
// The function reads three files when present:
//
//   - <runDir>/workflow.yaml — the spec the runtime was
//     executing. Decoded via coreworkflow.UnmarshalYAML.
//   - <runDir>/heal.json — the marker the goal command
//     wrote; carries the refined goal summary and the
//     goal text. Optional — when missing, the function
//     falls back to empty strings for those fields.
//   - <runDir>/summary.json — the runtime's per-run
//     summary. Decoded into a corerun.Summary and
//     flattened onto the resulting RunResult. The
//     terminal status comes from this file too.
//
// Returns an error only when workflow.yaml cannot be
// loaded (no spec → no heal possible). A missing
// summary.json is non-fatal: the heal defaults the
// terminal status to RunFailed and lets the healer's
// strategy dispatch fall back to fixAndRerun.
func HealContextFromRunDir(runDir, goalText string) (*HealContext, error) {
	if runDir == "" {
		return nil, fmt.Errorf("healer: runDir is required")
	}
	// Read the prior spec.
	specPath := filepath.Join(runDir, "workflow.yaml")
	specBytes, err := os.ReadFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("healer: read prior spec at %s: %w", specPath, err)
	}
	spec, err := unmarshalSpecFromYAML(specBytes)
	if err != nil {
		return nil, fmt.Errorf("healer: decode prior spec: %w", err)
	}

	// Read the optional heal marker. We do not fail when
	// the marker is absent; the function still works
	// for in-process heals where the goal command did
	// not get to write the marker.
	var refined *run.RefinedSummary
	var healGoal string
	markerPath := filepath.Join(runDir, "heal.json")
	if data, mErr := os.ReadFile(markerPath); mErr == nil {
		var marker healMarkerFile
		if jErr := json.Unmarshal(data, &marker); jErr == nil {
			healGoal = marker.GoalText
			if marker.RefinedSummary != nil {
				refined = marker.RefinedSummary
			}
		}
	}
	if healGoal == "" {
		healGoal = goalText
	}

	// Read the optional summary.json. When missing we
	// default the prior result to RunFailed so the
	// healer's dispatch table takes the
	// fixAndResume/fixAndRerun path (the spec is
	// non-empty so a fresh relaunch is possible).
	runResult := runworkflow.RunResult{
		Status: run.RunFailed,
	}
	summaryPath := filepath.Join(runDir, "summary.json")
	if data, sErr := os.ReadFile(summaryPath); sErr == nil {
		var summary run.Summary
		if jErr := json.Unmarshal(data, &summary); jErr == nil {
			if summary.Status != "" {
				runResult.Status = summary.Status
			}
			runResult.Summary = summary
		}
	}

	// Read events.jsonl and build a structured snapshot of
	// the failure. Tolerates missing/invalid events.jsonl —
	// returns nil and we leave PriorFailure unset.
	priorFailure := buildPriorFailure(runDir, spec, runResult)

	runID := filepath.Base(runDir)
	return &HealContext{
		PriorSpec:      spec,
		PriorSpecYAML:  string(specBytes),
		PriorSpecPath:  specPath,
		PriorRefined:   refined,
		PriorRunID:     runID,
		PriorRunDir:    runDir,
		PriorRunResult: runResult,
		Goal:           healGoal,
		PriorFailure:   priorFailure,
	}, nil
}

// healMarkerFile mirrors the on-disk marker written by
// the goal command. Kept in this file (rather than
// types.go) so the helper above and the daemon-side
// reader share a single source of truth for the JSON
// shape. The marker is best-effort: missing fields are
// tolerated.
type healMarkerFile struct {
	Version         int                    `json:"version"`
	RunID           string                 `json:"run_id"`
	GoalText        string                 `json:"goal_text"`
	RefinedSummary  *run.RefinedSummary `json:"refined_summary,omitempty"`
	MaxRounds       int                    `json:"max_rounds"`
	Provider        string                 `json:"provider"`
	Model           string                 `json:"model"`
	CreatedAt       string                 `json:"created_at,omitempty"`
	Status          string                 `json:"status"`
	Attempts        int                    `json:"attempts"`
	LastAttemptedAt *string                `json:"last_attempted_at,omitempty"`
}

// unmarshalSpecFromYAML decodes raw YAML bytes into a
// coreworkflow.WorkflowSpec. Used by HealContextFromRunDir
// to read the prior spec from the run directory. Mirrors
// the encoder used by the launcher (coreworkflow.MarshalYAML)
// so the round-trip preserves the fields the healer needs.
func unmarshalSpecFromYAML(data []byte) (*coreworkflow.WorkflowSpec, error) {
	var spec coreworkflow.WorkflowSpec
	if err := yaml.Unmarshal(data, &spec); err != nil {
		return nil, err
	}
	return &spec, nil
}

// eventRecord is a minimal view of a single events.jsonl
// line. The runtime emits a richer struct in the package
// internal/core/run, but for the heal prompt we only need
// the fields the LLM reasons against. Unknown fields are
// dropped on Unmarshal.
type eventRecord struct {
	Type      string                 `json:"type"`
	Timestamp time.Time              `json:"ts"`
	RunID     string                 `json:"run_id,omitempty"`
	NodeID    string                 `json:"node_id,omitempty"`
	Attempt   int                    `json:"attempt,omitempty"`
	Data      map[string]any         `json:"data,omitempty"`
}

// buildPriorFailure lê <runDir>/events.jsonl + o spec
// carregado e retorna um `PriorFailure` populado com
// per-node summaries, event counts, recent events, e
// heurísticas pré-computadas ("provider-side", "bash-side",
// "spec-side"). É tolerante: se events.jsonl não existir,
// for inválido, ou se não houver nós falhados, retorna
// nil. Os callers devem tratar nil como "no enrichment
// available; proceed with the legacy FailureReason path".
//
// Heurísticas:
//   - count("agent.process_restart") > 0 em qualquer nó
//     falho → SuggestedStrategy = "return_with_blockers";
//     SuggestedBlockers = ["provider <name> unhealthy;
//     check AGENTFLOW_<NAME>_PATH or circuit breaker state"].
//   - NodeStatus == NodeFailed AND NodeSpec.Kind == "bash"
//     AND ExitCode != 0 AND Error != "" →
//     SuggestedStrategy = "fix_spec".
//   - summary.FirstError contém "validation" / "schema" →
//     SuggestedStrategy = "fix_spec".
//   - default → SuggestedStrategy = "fix_spec".
//
// Tamanhos:
//   - Read até 4 KiB de events.jsonl via bufio.Scanner.
//   - Retém os últimos 10 eventos por nó.
//   - Trunca fields a 1024 chars para não estourar o
//     prompt.
func buildPriorFailure(runDir string, spec *coreworkflow.WorkflowSpec, rr runworkflow.RunResult) *PriorFailure {
	if runDir == "" {
		return nil
	}
	// Find which nodes are "failed" (Failed/Timeout/Cancelled).
	failedNodeIDs := map[string]bool{}
	for id, n := range rr.Summary.Nodes {
		if n.Status == run.NodeFailed || n.Status == run.NodeTimeout || n.Status == run.NodeCancelled {
			failedNodeIDs[id] = true
		}
	}
	if len(failedNodeIDs) == 0 {
		return nil
	}
	// Read events.jsonl.
	eventsPath := filepath.Join(runDir, "events.jsonl")
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		// No events.jsonl: no enrichment, but we
		// still emit a minimal PriorFailure with
		// the run-level heuristic so the LLM sees
		// the failure reason.
		return buildMinimalPriorFailure(spec, rr, failedNodeIDs)
	}
	// Parse line by line. Cap how much we read to
	// keep memory bounded.
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	const maxEvents = 4096
	events := make([]eventRecord, 0, 64)
	for scanner.Scan() {
		if len(events) >= maxEvents {
			break
		}
		var ev eventRecord
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			continue
		}
		if ev.NodeID != "" && failedNodeIDs[ev.NodeID] {
			events = append(events, ev)
		}
	}
	// Group events by NodeID. Keep the last 10 per node.
	perNodeEvents := map[string][]eventRecord{}
	for _, ev := range events {
		perNodeEvents[ev.NodeID] = append(perNodeEvents[ev.NodeID], ev)
	}
	for id := range perNodeEvents {
		ev := perNodeEvents[id]
		if len(ev) > 10 {
			ev = ev[len(ev)-10:]
			perNodeEvents[id] = ev
		}
	}
	// Build per-node summaries.
	summaries := make([]FailedNodeSummary, 0, len(failedNodeIDs))
	heuristicSet := map[string]bool{}
	providerSide := false
	for id := range failedNodeIDs {
		// Find spec node.
		var nodeSpec *coreworkflow.NodeSpec
		if spec != nil {
			for i := range spec.Nodes {
				if spec.Nodes[i].ID == id {
					nodeSpec = &spec.Nodes[i]
					break
				}
			}
		}
		// Find summary node.
		var n run.NodeResult
		if x, ok := rr.Summary.Nodes[id]; ok {
			n = x
		}
		// Count events.
		counts := map[string]int{}
		var recent []RecentEvent
		for _, ev := range perNodeEvents[id] {
			counts[ev.Type]++
			recent = append(recent, RecentEvent{
				Type:      ev.Type,
				Timestamp: ev.Timestamp.Format(time.RFC3339),
				NodeID:    ev.NodeID,
				Data:      ev.Data,
			})
		}
		// Extract command and prompt from spec.
		var command, prompt, workingDir string
		var envMap map[string]string
		if nodeSpec != nil {
			command = nodeSpec.Command
			prompt = nodeSpec.Prompt
			workingDir = nodeSpec.WorkingDir
			envMap = nodeSpec.Env
		}
		// If node.bash.warning has a "command" field, prefer
		// that (it's what the runtime actually executed).
		for _, ev := range perNodeEvents[id] {
			if ev.Type == "node.bash.warning" {
				if cmd, ok := ev.Data["command"].(string); ok && cmd != "" {
					command = cmd
				}
				if wd, ok := ev.Data["working_dir"].(string); ok && wd != "" {
					workingDir = wd
				}
			}
		}
		// Detect provider name from event data.
		providerName := ""
		if nodeSpec != nil {
			providerName = nodeSpec.Provider
		}
		// Count provider process restarts.
		if counts["agent.process_restart"] > 0 {
			providerSide = true
			heuristicSet["provider-side"] = true
		}
		// Build exit code pointer.
		var exitCode *int
		if n.ExitCode != nil {
			ec := *n.ExitCode
			exitCode = &ec
		}
		// Format recent events' Data as a one-liner per
		// event, truncating to 256 chars to keep the
		// prompt bounded.
		recentTrimmed := make([]RecentEvent, 0, len(recent))
		for _, re := range recent {
			if re.Data == nil {
				recentTrimmed = append(recentTrimmed, RecentEvent{
					Type:      re.Type,
					Timestamp: re.Timestamp,
					NodeID:    re.NodeID,
					Data:      map[string]any{},
				})
				continue
			}
			// Keep only relevant keys per event type
			// to keep prompt compact.
			trimmed := trimEventData(re.Type, re.Data)
			recentTrimmed = append(recentTrimmed, RecentEvent{
				Type:      re.Type,
				Timestamp: re.Timestamp,
				NodeID:    re.NodeID,
				Data:      trimmed,
			})
		}
		summaries = append(summaries, FailedNodeSummary{
			NodeID:      id,
			Kind:        statusToString(n.Status),
			Status:      statusToString(n.Status),
			Provider:    providerName,
			Model:       "",
			Error:       truncateString(n.Error, 1024),
			Stderr:      truncateString(n.Stderr, 1024),
			Stdout:      truncateString(n.Stdout, 1024),
			ExitCode:    exitCode,
			Command:     command,
			Prompt:      prompt,
			WorkingDir:  workingDir,
			Env:         envMap,
			EventCounts: counts,
			RecentEvents: recentTrimmed,
		})
	}
	// Determine SuggestedStrategy and SuggestedBlockers.
	strategy := "fix_spec"
	var blockers []string
	// Heuristic 1: provider-side (agent.process_restart > 0).
	if providerSide {
		strategy = "return_with_blockers"
		heuristicSet["provider-side"] = true
		// Discover provider name from any provider restart event.
		provName := ""
		for _, ev := range events {
			if ev.Type == "agent.process_restart" {
				if p, ok := ev.Data["provider"].(string); ok && p != "" {
					provName = p
					break
				}
			}
		}
		if provName == "" {
			provName = "agent"
		}
		blockers = append(blockers, fmt.Sprintf("provider %s unhealthy; check AGENTFLOW_%s_PATH or circuit breaker state", provName, strings.ToUpper(provName)))
	}
	// Heuristic 2: bash + exit code != 0 + error.
	for _, s := range summaries {
		if s.Kind != "bash" {
			continue
		}
		if s.ExitCode == nil || *s.ExitCode == 0 {
			continue
		}
		if s.Error == "" && s.Stderr == "" {
			continue
		}
		heuristicSet["bash-side"] = true
		break
	}
	// Heuristic 3: validation/schema.
	if strings.Contains(rr.Summary.FirstError, "validation") ||
		strings.Contains(rr.Summary.FirstError, "schema") {
		heuristicSet["spec-side"] = true
	}
	// Heuristic 4: template/syntax error. The LLM sometimes
	// generates templates (e.g. for the `with` field or
	// `prompt` interpolation) that reference keys that
	// don't exist in the parent node's output. The runtime
	// reports this as "template expression ..." with a `^`
	// marker pointing at the bad position. Detecting this
	// pattern lets the LLM look at the template path and
	// the parent node's actual output keys (we include
	// the full error in fn.Error with the marker) to
	// understand what to fix.
	templateError := false
	for _, s := range summaries {
		if strings.Contains(s.Error, "template expression") {
			templateError = true
			break
		}
	}
	if templateError {
		heuristicSet["template-side"] = true
	}
	// Heuristics slice (ordered for determinism).
	heuristics := make([]string, 0, len(heuristicSet))
	for _, k := range []string{"provider-side", "bash-side", "template-side", "spec-side"} {
		if heuristicSet[k] {
			heuristics = append(heuristics, k)
		}
	}
	if len(heuristics) == 0 {
		heuristics = []string{"unknown — see failure_reason and per_node below"}
	}
	return &PriorFailure{
		Heuristics:        heuristics,
		FailedNodes:       summaries,
		SuggestedStrategy: strategy,
		SuggestedBlockers: blockers,
	}
}

// buildMinimalPriorFailure is the fallback when
// events.jsonl is missing or unreadable. We still emit
// per-node summaries from summary.json (so the LLM gets
// command/prompt/working_dir/env) but without event
// counts or recent events.
func buildMinimalPriorFailure(spec *coreworkflow.WorkflowSpec, rr runworkflow.RunResult, failedNodeIDs map[string]bool) *PriorFailure {
	summaries := make([]FailedNodeSummary, 0, len(failedNodeIDs))
	for id := range failedNodeIDs {
		var nodeSpec *coreworkflow.NodeSpec
		if spec != nil {
			for i := range spec.Nodes {
				if spec.Nodes[i].ID == id {
					nodeSpec = &spec.Nodes[i]
					break
				}
			}
		}
		var n run.NodeResult
		if x, ok := rr.Summary.Nodes[id]; ok {
			n = x
		}
		var exitCode *int
		if n.ExitCode != nil {
			ec := *n.ExitCode
			exitCode = &ec
		}
		summaries = append(summaries, FailedNodeSummary{
			NodeID:      id,
			Kind:        statusToString(n.Status),
			Status:      statusToString(n.Status),
			Provider:    ifs(nodeSpec != nil, nodeSpec.Provider, ""),
			Command:     ifs(nodeSpec != nil, nodeSpec.Command, ""),
			Prompt:      ifs(nodeSpec != nil, nodeSpec.Prompt, ""),
			WorkingDir:  ifs(nodeSpec != nil, nodeSpec.WorkingDir, ""),
			Env:         ifsMap(nodeSpec != nil, nodeSpec.Env, nil),
			Error:       truncateString(n.Error, 1024),
			Stderr:      truncateString(n.Stderr, 1024),
			Stdout:      truncateString(n.Stdout, 1024),
			ExitCode:    exitCode,
			EventCounts: map[string]int{},
			RecentEvents: nil,
		})
	}
	heuristics := []string{}
	if strings.Contains(rr.Summary.FirstError, "validation") || strings.Contains(rr.Summary.FirstError, "schema") {
		heuristics = append(heuristics, "spec-side")
	}
	if len(heuristics) == 0 {
		heuristics = []string{"unknown — see failure_reason and per_node below"}
	}
	return &PriorFailure{
		Heuristics:        heuristics,
		FailedNodes:       summaries,
		SuggestedStrategy: "fix_spec",
		SuggestedBlockers: nil,
	}
}

// statusToString converts a corerun.NodeStatus to a
// human-readable string.
func statusToString(s run.NodeStatus) string {
	if s == "" {
		return ""
	}
	return string(s)
}

// trimEventData returns a copy of the event Data map
// with only the keys relevant for the heal prompt,
// truncated to 256 chars per value.
func trimEventData(eventType string, data map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range data {
		// Drop noisy/uninformative keys.
		switch k {
		case "warning":
			continue
		}
		// Per-type whitelist of keys we keep.
		keep := false
		switch eventType {
		case "agent.process_restart":
			keep = k == "provider" || k == "restart" || k == "max_process_restarts" || k == "on_process_dead"
		case "node.bash.warning":
			keep = k == "shell" || k == "working_dir" || k == "command"
		case "node.long_running":
			keep = k == "provider" || k == "soft_timeout_sec" || k == "elapsed_sec" || k == "on_long_running"
		default:
			keep = true
		}
		if !keep {
			continue
		}
		// Truncate string values.
		switch x := v.(type) {
		case string:
			out[k] = truncateString(x, 256)
		default:
			out[k] = v
		}
	}
	return out
}

// truncateString clips s to max bytes, appending an
// ellipsis when it had to be cut. Used to keep the
// prior-failure payload bounded.
func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return s[:max]
	}
	return s[:max-3] + "..."
}

// ifs is a small helper to return a default when a
// pointer is nil.
func ifs[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

// ifsMap is the map-friendly version.
func ifsMap[K comparable, V any](cond bool, a, b map[K]V) map[K]V {
	if cond {
		return a
	}
	return b
}
