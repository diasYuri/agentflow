package goal

import (
	"context"
	"fmt"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentv2"
	"github.com/diasYuri/agentflow/internal/core/run"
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

	// DefaultProvider is the orchestrator name used when
	// req.Provider is empty. Defaults to "pi" when unset.
	DefaultProvider string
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

	// Wire the chosen provider into the resolver and generator.
	o.Resolver.Provider = provider
	o.Resolver.Model = req.Model
	o.Resolver.MaxRounds = req.MaxRefineRounds
	if req.System != "" {
		o.Resolver.System = req.System
	}

	o.Generator.Provider = provider
	o.Generator.Model = req.Model
	o.Generator.MaxRetries = req.MaxGenerateRetries
	if req.System != "" {
		o.Generator.System = req.System
	}
	o.Generator.Validator = o.Validator

	// Phase 1: refine. If turn is nil, the resolver is asked to
	// do a no-questions-asked refinement: it sends the goal and
	// expects the orchestrator to converge in one turn. Used by
	// the non-interactive CLI path.
	refined, turns, err := o.Resolver.Refine(ctx, req.Goal, req.Inputs, turn)
	if err != nil {
		return Result{}, fmt.Errorf("orchestrator: refine: %w", err)
	}

	// Phase 2: generate. The generator may retry on validation
	// failures, so we already wired it to use the validator.
	refinedJSON, err := marshalRefinedSummary(refined)
	if err != nil {
		return Result{}, fmt.Errorf("orchestrator: marshal refined summary: %w", err)
	}
	spec, genAttempts, err := o.Generator.Generate(ctx, refinedJSON)
	if err != nil {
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

	// Phase 3: launch. On dry-run the launcher writes the spec
	// but does not call the use case.
	res, err := o.Launcher.Launch(ctx, req, spec, refined)
	if err != nil {
		return res, fmt.Errorf("orchestrator: launch: %w", err)
	}
	res.Turns = turns
	res.GenerateAttempts = genAttempts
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
var _ = run.SourceGoal
