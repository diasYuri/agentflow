package goal

import (
	"context"
	"fmt"

	appgoal "github.com/diasYuri/agentflow/internal/app/goal"
	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Runner interface {
	Orchestrate(context.Context, appgoal.Request, appgoal.ResolverTurn) (appgoal.Result, error)
}

type Facade struct {
	Harness  *appmaestro.Service
	Goal     Runner
	Scope    coreworkspace.Context
	Actor    coremaestro.Actor
	Evaluate bool
	Provider string
}

func (f Facade) Orchestrate(ctx context.Context, request appgoal.Request, turn appgoal.ResolverTurn) (appgoal.Result, error) {
	if f.Harness == nil || f.Goal == nil {
		return appgoal.Result{}, fmt.Errorf("maestro goal facade requires harness and goal orchestrator")
	}
	actor := f.Actor
	if actor.ID == "" {
		actor = coremaestro.Actor{ID: "agentflow-goal", Kind: coremaestro.ActorService}
	}
	objective, err := f.Harness.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Scope: f.Scope, Actor: actor, Intent: request.Goal})
	if err != nil {
		return appgoal.Result{}, fmt.Errorf("create maestro objective: %w", err)
	}
	if _, err := f.Harness.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{Scope: f.Scope, ObjectiveID: objective.ID, Actor: actor}); err != nil {
		return appgoal.Result{}, fmt.Errorf("approve maestro objective: %w", err)
	}
	plan, err := f.Harness.PlanObjective(ctx, appmaestro.PlanObjectiveInput{Scope: f.Scope, ObjectiveID: objective.ID, Actor: actor})
	if err != nil {
		return appgoal.Result{}, fmt.Errorf("plan maestro objective: %w", err)
	}
	if len(plan.Tasks) == 0 {
		return appgoal.Result{}, fmt.Errorf("maestro plan %q has no task for legacy goal", plan.ID)
	}
	provider := request.Provider
	if provider == "" {
		provider = f.Provider
	}
	if _, err := f.Harness.Assign(ctx, appmaestro.AssignInput{Scope: f.Scope, Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: plan.Tasks[0].ID, Provider: provider, Model: request.Model}); err != nil {
		return appgoal.Result{}, fmt.Errorf("assign maestro objective: %w", err)
	}
	result, runErr := f.Goal.Orchestrate(ctx, request, turn)
	if runErr != nil {
		_, _ = f.Harness.FailObjective(context.WithoutCancel(ctx), appmaestro.FailObjectiveInput{Scope: f.Scope, ObjectiveID: objective.ID, Actor: actor, Reason: runErr.Error()})
		return result, runErr
	}
	if result.RunID == "" {
		return result, nil
	}
	if !f.Evaluate {
		if _, err := f.Harness.CompleteObjective(ctx, appmaestro.CompleteObjectiveInput{Scope: f.Scope, ObjectiveID: objective.ID, Actor: actor, OutputRef: result.RunID}); err != nil {
			return result, fmt.Errorf("complete maestro objective: %w", err)
		}
		return result, nil
	}
	if _, err := f.Harness.Evaluate(ctx, appmaestro.EvaluateInput{Scope: f.Scope, ObjectiveID: objective.ID, Actor: actor, OutputRef: result.RunID}); err != nil {
		return result, fmt.Errorf("evaluate maestro objective: %w", err)
	}
	return result, nil
}
