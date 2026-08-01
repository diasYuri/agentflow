package maestro

import (
	"encoding/json"
	"strings"
	"testing"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestPlanValidateDependencies(t *testing.T) {
	base := Plan{
		ID: "plan-1", ObjectiveID: "objective-1", Scope: coreworkspace.Context{}, Actor: Actor{ID: "user-1", Kind: ActorUser}, Version: 1, Status: PlanApproved,
	}
	tests := []struct {
		name  string
		tasks []Task
		want  string
	}{
		{name: "valid dag", tasks: []Task{{ID: "one", Title: "one", Status: TaskReady}, {ID: "two", Title: "two", Dependencies: []string{"one"}, Status: TaskPending}}},
		{name: "unknown dependency", tasks: []Task{{ID: "one", Title: "one", Dependencies: []string{"missing"}, Status: TaskPending}}, want: "unknown task"},
		{name: "cycle", tasks: []Task{{ID: "one", Title: "one", Dependencies: []string{"two"}, Status: TaskPending}, {ID: "two", Title: "two", Dependencies: []string{"one"}, Status: TaskPending}}, want: "cycle"},
		{name: "duplicate", tasks: []Task{{ID: "one", Title: "one", Status: TaskPending}, {ID: "one", Title: "again", Status: TaskPending}}, want: "duplicate"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := base
			plan.Tasks = test.tasks
			err := plan.Validate()
			if test.want == "" && err != nil {
				t.Fatal(err)
			}
			if test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestEventSchemaAcceptsAdditiveFields(t *testing.T) {
	var event EventEnvelope
	if err := json.Unmarshal([]byte(`{"id":"event-1","schema_version":1,"aggregate_type":"objective","aggregate_id":"objective-1","type":"objective.created","scope":{},"actor":{"id":"user-1","kind":"user"},"version":1,"correlation_id":"correlation-1","future_field":"compatible"}`), &event); err != nil {
		t.Fatal(err)
	}
	if err := event.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestObjectiveTransitions(t *testing.T) {
	tests := []struct {
		from ObjectiveStatus
		to   ObjectiveStatus
		want bool
	}{
		{ObjectivePendingApproval, ObjectiveApproved, true},
		{ObjectiveApproved, ObjectivePlanning, true},
		{ObjectivePlanning, ObjectivePlanningFailed, true},
		{ObjectivePlanned, ObjectiveCompleted, true},
		{ObjectiveCancelled, ObjectiveApproved, false},
		{ObjectivePendingApproval, ObjectiveCompleted, false},
	}
	for _, test := range tests {
		if got := test.from.CanTransition(test.to); got != test.want {
			t.Errorf("%s -> %s = %t, want %t", test.from, test.to, got, test.want)
		}
	}
}

func TestEventEnvelopeRequiresCorrelationAndActor(t *testing.T) {
	event := EventEnvelope{
		ID: "event-1", SchemaVersion: EventSchemaVersion, AggregateType: "objective", AggregateID: "objective-1", Type: "objective.created",
		Scope: coreworkspace.Context{}, Actor: Actor{ID: "user-1", Kind: ActorUser}, Version: 1,
	}
	if err := event.Validate(); err == nil || !strings.Contains(err.Error(), "correlation") {
		t.Fatalf("error = %v, want correlation error", err)
	}
	event.CorrelationID = "correlation-1"
	if err := event.Validate(); err != nil {
		t.Fatal(err)
	}
}
