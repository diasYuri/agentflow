package maestro_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type planner struct {
	tasks []coremaestro.Task
	err   error
}

func (p planner) Plan(context.Context, coremaestro.Objective) ([]coremaestro.Task, error) {
	return p.tasks, p.err
}

type evaluator struct {
	result coremaestro.Evaluation
	err    error
}

type taskDelegator struct {
	delegations   int
	cancellations int
}

func (d *taskDelegator) Delegate(_ context.Context, task coremaestro.Task, _ coremaestro.AgentAssignment) (coremaestro.DelegationReference, error) {
	d.delegations++
	return coremaestro.DelegationReference{ExecutionID: "execution-" + task.ID}, nil
}

func (d *taskDelegator) Cancel(context.Context, coremaestro.Task, coremaestro.AgentAssignment, coremaestro.DelegationReference) error {
	d.cancellations++
	return nil
}

type deliveryGateway struct{ calls int }

func (g *deliveryGateway) Deliver(context.Context, coremaestro.EngineeringChange) (coremaestro.DeliveryReceipt, error) {
	g.calls++
	return coremaestro.DeliveryReceipt{ExternalRef: "https://scm.example/pr/1", CIRef: "https://ci.example/1", ReviewRef: "https://scm.example/reviews/1"}, nil
}

func (e evaluator) Evaluate(context.Context, coremaestro.Objective, string) (coremaestro.Evaluation, error) {
	return e.result, e.err
}

func TestControlPlaneLifecycleEmitsNormalizedAssignmentTelemetry(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	service := newService(t, store, planner{tasks: []coremaestro.Task{{ID: "task-1", Title: "implement", Status: coremaestro.TaskReady}}}, evaluator{result: coremaestro.Evaluation{Status: coremaestro.EvaluationPassed, Evidence: []coremaestro.Evidence{{Kind: "test", Ref: "run-1"}}}}, now)
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	objective, err := service.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "implement maestro", CorrelationID: "corr-create"})
	if err != nil || objective.Status != coremaestro.ObjectivePendingApproval {
		t.Fatalf("create = %#v, %v", objective, err)
	}
	objective, err = service.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{ObjectiveID: objective.ID, Actor: actor, CorrelationID: "corr-approve"})
	if err != nil || objective.Status != coremaestro.ObjectiveApproved {
		t.Fatalf("approve = %#v, %v", objective, err)
	}
	plan, err := service.PlanObjective(ctx, appmaestro.PlanObjectiveInput{ObjectiveID: objective.ID, Actor: actor, CorrelationID: "corr-plan"})
	if err != nil || len(plan.Tasks) != 1 {
		t.Fatalf("plan = %#v, %v", plan, err)
	}
	assignment, err := service.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: "task-1", Provider: "codex", Model: "gpt-5", Capabilities: []string{"code"}, CorrelationID: "corr-assign"})
	if err != nil {
		t.Fatal(err)
	}
	if assignment.Provider != "codex" || assignment.Model != "gpt-5" {
		t.Fatalf("assignment = %#v", assignment)
	}
	evaluation, err := service.Evaluate(ctx, appmaestro.EvaluateInput{ObjectiveID: objective.ID, Actor: actor, OutputRef: "run-1", CorrelationID: "corr-evaluate"})
	if err != nil || evaluation.Status != coremaestro.EvaluationPassed {
		t.Fatalf("evaluate = %#v, %v", evaluation, err)
	}
	objective, err = service.GetObjective(ctx, objective.Scope, objective.ID)
	if err != nil || objective.Status != coremaestro.ObjectiveCompleted {
		t.Fatalf("objective = %#v, %v", objective, err)
	}
	events, _, err := store.ReadEvents(ctx, objective.Scope, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	var assignmentEvent coremaestro.EventEnvelope
	for _, event := range events {
		if event.Type == "assignment.created" {
			assignmentEvent = event
		}
		if event.Actor.ID == "" || event.CorrelationID == "" || event.SchemaVersion != coremaestro.EventSchemaVersion {
			t.Fatalf("incomplete normalized event %#v", event)
		}
	}
	if assignmentEvent.Provider != "codex" || assignmentEvent.Model != "gpt-5" || assignmentEvent.ObjectiveID != objective.ID {
		t.Fatalf("assignment event = %#v", assignmentEvent)
	}
}

func TestPlannerAndEvaluatorFailuresAreTerminal(t *testing.T) {
	tests := []struct {
		name      string
		planner   planner
		evaluator evaluator
		want      coremaestro.ObjectiveStatus
		run       func(*appmaestro.Service, string, coremaestro.Actor) error
	}{
		{
			name: "planner", planner: planner{err: errors.New("planner unavailable")}, want: coremaestro.ObjectivePlanningFailed,
			run: func(service *appmaestro.Service, objectiveID string, actor coremaestro.Actor) error {
				_, err := service.PlanObjective(context.Background(), appmaestro.PlanObjectiveInput{ObjectiveID: objectiveID, Actor: actor})
				return err
			},
		},
		{
			name: "evaluator", planner: planner{tasks: []coremaestro.Task{{ID: "task-1", Title: "implement", Status: coremaestro.TaskReady}}}, evaluator: evaluator{err: errors.New("evaluator unavailable")}, want: coremaestro.ObjectiveEvaluationFailed,
			run: func(service *appmaestro.Service, objectiveID string, actor coremaestro.Actor) error {
				plan, err := service.PlanObjective(context.Background(), appmaestro.PlanObjectiveInput{ObjectiveID: objectiveID, Actor: actor})
				if err != nil || plan.ID == "" {
					return err
				}
				_, err = service.Evaluate(context.Background(), appmaestro.EvaluateInput{ObjectiveID: objectiveID, Actor: actor, OutputRef: "run-1"})
				return err
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, err := maestrosqlite.Open(context.Background(), filepath.Join(t.TempDir(), "maestro.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			service := newService(t, store, test.planner, test.evaluator, time.Now().UTC())
			actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
			objective, err := service.CreateObjective(context.Background(), appmaestro.CreateObjectiveInput{Actor: actor, Intent: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.ApproveObjective(context.Background(), appmaestro.ApproveObjectiveInput{ObjectiveID: objective.ID, Actor: actor}); err != nil {
				t.Fatal(err)
			}
			if err := test.run(service, objective.ID, actor); err == nil {
				t.Fatal("expected failure")
			}
			objective, err = service.GetObjective(context.Background(), objective.Scope, objective.ID)
			if err != nil || objective.Status != test.want {
				t.Fatalf("objective = %#v, %v", objective, err)
			}
		})
	}
}

func TestDelegationRespectsDependenciesIsIdempotentAndCancelsActiveTasks(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	service := newService(t, store, planner{tasks: []coremaestro.Task{
		{ID: "design", Title: "design", Status: coremaestro.TaskReady, Strategy: coremaestro.TaskStrategyAgent},
		{ID: "implement", ParentTaskID: "design", Title: "implement", Dependencies: []string{"design"}, Status: coremaestro.TaskReady, Strategy: coremaestro.TaskStrategyAgent},
		{ID: "test", ParentTaskID: "implement", Title: "test", Dependencies: []string{"implement"}, Status: coremaestro.TaskPending, Strategy: coremaestro.TaskStrategyAgent},
	}}, evaluator{}, now)
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	objective, err := service.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "deliver a change"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{ObjectiveID: objective.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	plan, err := service.PlanObjective(ctx, appmaestro.PlanObjectiveInput{ObjectiveID: objective.ID, Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: "implement", Provider: "codex"}); err == nil {
		t.Fatal("expected dependency assignment to be rejected")
	}
	if _, err := service.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: "design", Provider: "codex", Capacity: 1, Requirements: []string{"code"}}); err != nil {
		t.Fatal(err)
	}
	delegator := &taskDelegator{}
	delegationSequence := 0
	delegation, err := appmaestro.NewDelegationService(store, delegator, func() string {
		delegationSequence++
		return "delegation-" + string(rune('0'+delegationSequence))
	}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	task, err := delegation.DelegateTask(ctx, appmaestro.DelegateTaskInput{PlanID: plan.ID, TaskID: "design", Actor: actor})
	if err != nil || task.Status != coremaestro.TaskRunning || task.ExecutionID == "" {
		t.Fatalf("delegation = %#v, %v", task, err)
	}
	if _, err := delegation.DelegateTask(ctx, appmaestro.DelegateTaskInput{PlanID: plan.ID, TaskID: "design", Actor: actor}); err != nil || delegator.delegations != 1 {
		t.Fatalf("idempotent delegation calls = %d, err = %v", delegator.delegations, err)
	}
	plan, err = delegation.CompleteTask(ctx, appmaestro.CompleteTaskInput{PlanID: plan.ID, TaskID: "design", Actor: actor, Succeeded: true})
	if err != nil || plan.Tasks[1].Status != coremaestro.TaskReady {
		t.Fatalf("completed plan = %#v, %v", plan, err)
	}
	if _, err := service.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: "implement", Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := delegation.DelegateTask(ctx, appmaestro.DelegateTaskInput{PlanID: plan.ID, TaskID: "implement", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	plan, err = delegation.CancelPlan(ctx, objective.Scope, plan.ID, actor, "")
	if err != nil || plan.Tasks[1].Status != coremaestro.TaskCancelled || plan.Tasks[2].Status != coremaestro.TaskCancelled || delegator.cancellations != 1 {
		t.Fatalf("cancelled plan = %#v, cancellations = %d, err = %v", plan, delegator.cancellations, err)
	}
}

func TestEngineeringDeliveryRequiresVerificationAndAuditsMergeDecision(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	service := newService(t, store, planner{}, evaluator{}, now)
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	objective, err := service.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "fix issue"})
	if err != nil {
		t.Fatal(err)
	}
	change, err := service.RecordEngineeringChange(ctx, coremaestro.EngineeringChange{Scope: objective.Scope, Actor: actor, ObjectiveID: objective.ID, Repository: "diasYuri/agentflow", BaseRevision: "main@abc", WorktreeRef: "worktree-1", DiffRef: "artifact:diff"}, "")
	if err != nil {
		t.Fatal(err)
	}
	gateway := &deliveryGateway{}
	deliverySequence := 0
	deliveryService, err := appmaestro.NewEngineeringDeliveryService(store, nil, gateway, func() string {
		deliverySequence++
		return "delivery-" + string(rune('0'+deliverySequence))
	}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deliveryService.Deliver(ctx, appmaestro.DeliverChangeInput{Scope: objective.Scope, Actor: actor, ChangeID: change.ID}); err == nil {
		t.Fatal("expected delivery without verification to be rejected")
	}
	if _, err := deliveryService.RecordVerification(ctx, appmaestro.RecordVerificationInput{Scope: objective.Scope, Actor: actor, ChangeID: change.ID, Status: coremaestro.VerificationPassed, Evidence: []coremaestro.Evidence{{Kind: "test", Ref: "run-1"}}}); err != nil {
		t.Fatal(err)
	}
	delivery, err := deliveryService.Deliver(ctx, appmaestro.DeliverChangeInput{Scope: objective.Scope, Actor: actor, ChangeID: change.ID})
	if err != nil || delivery.ExternalRef == "" || gateway.calls != 1 {
		t.Fatalf("delivery = %#v, calls = %d, err = %v", delivery, gateway.calls, err)
	}
	delivery, err = deliveryService.ApplyFeedback(ctx, appmaestro.DeliveryFeedbackInput{Scope: objective.Scope, Actor: actor, DeliveryID: delivery.ID, Status: coremaestro.DeliveryApproved, MergeDecision: coremaestro.MergePending})
	if err != nil || delivery.Status != coremaestro.DeliveryApproved {
		t.Fatalf("approval feedback = %#v, %v", delivery, err)
	}
	delivery, err = deliveryService.ApplyFeedback(ctx, appmaestro.DeliveryFeedbackInput{Scope: objective.Scope, Actor: actor, DeliveryID: delivery.ID, Status: coremaestro.DeliveryMerged, MergeDecision: coremaestro.MergeApproved})
	if err != nil || delivery.MergeDecision != coremaestro.MergeApproved {
		t.Fatalf("feedback = %#v, %v", delivery, err)
	}
	change, err = store.GetEngineeringChange(ctx, objective.Scope, change.ID)
	if err != nil || change.Status != coremaestro.ChangeMerged || change.MergeDecision != coremaestro.MergeApproved {
		t.Fatalf("change = %#v, %v", change, err)
	}
}

func TestReplanningRequiresPauseAndPreservesPlanHistory(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	service := newService(t, store, planner{tasks: []coremaestro.Task{{ID: "one", Title: "one", Status: coremaestro.TaskReady}}}, evaluator{}, time.Now().UTC())
	objective, err := service.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "plan safely"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{ObjectiveID: objective.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	first, err := service.PlanObjective(ctx, appmaestro.PlanObjectiveInput{ObjectiveID: objective.ID, Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RevisePlan(ctx, appmaestro.RevisePlanInput{ObjectiveID: objective.ID, Actor: actor, Tasks: []coremaestro.Task{{ID: "two", Title: "two", Status: coremaestro.TaskReady}}}); err == nil {
		t.Fatal("expected active plan revision to be rejected")
	}
	if _, err := service.PauseObjective(ctx, appmaestro.ObjectiveActionInput{ObjectiveID: objective.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	revised, err := service.RevisePlan(ctx, appmaestro.RevisePlanInput{ObjectiveID: objective.ID, Actor: actor, Tasks: []coremaestro.Task{{ID: "two", Title: "two", Status: coremaestro.TaskReady}}})
	if err != nil || revised.Status != coremaestro.PlanDraft || revised.Version <= first.Version {
		t.Fatalf("revised = %#v, err = %v", revised, err)
	}
	if _, err := service.ApprovePlan(ctx, appmaestro.ApprovePlanInput{ObjectiveID: objective.ID, PlanID: revised.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	plans, err := service.Plans(ctx, objective.Scope, objective.ID)
	if err != nil || len(plans) != 2 || plans[0].Status != coremaestro.PlanSuperseded || plans[1].Status != coremaestro.PlanApproved {
		t.Fatalf("plans = %#v, err = %v", plans, err)
	}
}

func TestAssignRoutesWhenProviderIsOmitted(t *testing.T) {
	ctx := context.Background()
	store, err := maestrosqlite.Open(ctx, filepath.Join(t.TempDir(), "maestro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC()
	sequence := 0
	telemetry, err := appmaestro.NewObservabilityService(store, func() string { sequence++; return "trace-" + string(rune('0'+sequence)) }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	actor := coremaestro.Actor{ID: "user-1", Kind: coremaestro.ActorUser}
	for index := 0; index < 20; index++ {
		if err := telemetry.RecordTrace(ctx, coremaestro.Trace{Scope: coreworkspace.Context{}, Actor: actor, TaskClass: "code", Provider: "codex", Model: "gpt", Status: coremaestro.TraceSucceeded, CorrelationID: "trace-" + string(rune('a'+index)), OccurredAt: now, Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	service := newService(t, store, planner{tasks: []coremaestro.Task{{ID: "task-1", Title: "implement", Status: coremaestro.TaskReady}}}, evaluator{}, now)
	policy := coremaestro.RoutingPolicy{Mode: coremaestro.RoutingAutomatic, Allowed: []coremaestro.RoutingCandidate{{Provider: "codex", Model: "gpt", Capacity: 1}}, Fallback: coremaestro.RoutingCandidate{Provider: "fake"}, MinimumSamples: 20, MinimumQuality: .8}
	if err := service.SetRouting(telemetry, policy); err != nil {
		t.Fatal(err)
	}
	objective, err := service.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "implement"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{ObjectiveID: objective.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	plan, err := service.PlanObjective(ctx, appmaestro.PlanObjectiveInput{ObjectiveID: objective.ID, Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	assignment, err := service.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: objective.ID, PlanID: plan.ID, TaskID: "task-1", TaskClass: "code"})
	if err != nil || assignment.Provider != "codex" || assignment.Model != "gpt" {
		t.Fatalf("assignment = %#v, %v", assignment, err)
	}
	shadowSequence := 0
	shadow, err := appmaestro.NewService(store, planner{tasks: []coremaestro.Task{{ID: "task-1", Title: "implement", Status: coremaestro.TaskReady}}}, nil, evaluator{}, func() string { shadowSequence++; return "shadow-" + string(rune('0'+shadowSequence)) }, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	shadowPolicy := policy
	shadowPolicy.Mode, shadowPolicy.Fallback = coremaestro.RoutingShadow, coremaestro.RoutingCandidate{Provider: "fake", Model: "baseline"}
	if err := shadow.SetRouting(telemetry, shadowPolicy); err != nil {
		t.Fatal(err)
	}
	shadowObjective, err := shadow.CreateObjective(ctx, appmaestro.CreateObjectiveInput{Actor: actor, Intent: "shadow"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = shadow.ApproveObjective(ctx, appmaestro.ApproveObjectiveInput{ObjectiveID: shadowObjective.ID, Actor: actor}); err != nil {
		t.Fatal(err)
	}
	shadowPlan, err := shadow.PlanObjective(ctx, appmaestro.PlanObjectiveInput{ObjectiveID: shadowObjective.ID, Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	shadowAssignment, err := shadow.Assign(ctx, appmaestro.AssignInput{Actor: actor, ObjectiveID: shadowObjective.ID, PlanID: shadowPlan.ID, TaskID: "task-1", TaskClass: "code"})
	if err != nil || shadowAssignment.Provider != "fake" || shadowAssignment.Model != "baseline" {
		t.Fatalf("shadow assignment = %#v, %v", shadowAssignment, err)
	}
	decisions, err := store.ListRoutingDecisions(ctx, coreworkspace.Context{}, "code", 10)
	if err != nil || len(decisions) < 2 || decisions[0].Applied || decisions[0].Selected.Provider != "codex" {
		t.Fatalf("shadow decisions = %#v, %v", decisions, err)
	}
}

func newService(t *testing.T, store *maestrosqlite.Store, plan planner, eval evaluator, now time.Time) *appmaestro.Service {
	t.Helper()
	sequence := 0
	service, err := appmaestro.NewService(store, plan, nil, eval, func() string {
		sequence++
		return "id-" + string(rune('0'+sequence))
	}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service
}
