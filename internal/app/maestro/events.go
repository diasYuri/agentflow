package maestro

import (
	"strings"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
)

func (s *Service) objectiveEvent(objective coremaestro.Objective, eventType, correlationID, decisionID string, data map[string]any) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{
		ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "objective", AggregateID: objective.ID,
		Type: eventType, Scope: objective.Scope, Actor: objective.Actor, ObjectiveID: objective.ID, DecisionID: decisionID,
		Version: objective.Version, CorrelationID: s.correlationID(correlationID), OccurredAt: s.now().UTC(), Data: data,
	}
}

func (s *Service) decisionEvent(decision coremaestro.Decision, eventType, correlationID string) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{
		ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "decision", AggregateID: decision.ID,
		Type: eventType, Scope: decision.Scope, Actor: decision.Actor, ObjectiveID: decision.ObjectiveID, PlanID: decision.PlanID,
		TaskID: decision.TaskID, DecisionID: decision.ID, Version: decision.Version, CorrelationID: s.correlationID(correlationID), OccurredAt: decision.CreatedAt,
	}
}

func (s *Service) planEvent(plan coremaestro.Plan, task coremaestro.Task, eventType, correlationID string, data map[string]any) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{
		ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "plan", AggregateID: plan.ID,
		Type: eventType, Scope: plan.Scope, Actor: plan.Actor, ObjectiveID: plan.ObjectiveID, PlanID: plan.ID,
		TaskID: task.ID, Version: plan.Version, CorrelationID: s.correlationID(correlationID), OccurredAt: s.now().UTC(), Data: data,
	}
}

func (s *Service) correlationID(value string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return s.newID()
}
