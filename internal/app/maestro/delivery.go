package maestro

import (
	"context"
	"fmt"
	"strings"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type EngineeringDeliveryService struct {
	repository ports.MaestroRepository
	policy     ports.EngineeringDeliveryPolicy
	gateway    ports.EngineeringDeliveryGateway
	newID      IDGenerator
	now        Clock
}

func NewEngineeringDeliveryService(repository ports.MaestroRepository, policy ports.EngineeringDeliveryPolicy, gateway ports.EngineeringDeliveryGateway, newID IDGenerator, now Clock) (*EngineeringDeliveryService, error) {
	if repository == nil || gateway == nil || newID == nil {
		return nil, fmt.Errorf("maestro repository, delivery gateway, and id generator are required")
	}
	if now == nil {
		now = time.Now
	}
	return &EngineeringDeliveryService{repository: repository, policy: policy, gateway: gateway, newID: newID, now: now}, nil
}

type RecordVerificationInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	ChangeID      string
	TaskID        string
	Status        coremaestro.VerificationStatus
	Summary       string
	Evidence      []coremaestro.Evidence
	CorrelationID string
}

func (s *EngineeringDeliveryService) RecordVerification(ctx context.Context, input RecordVerificationInput) (coremaestro.VerificationReport, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.VerificationReport{}, err
	}
	change, err := s.repository.GetEngineeringChange(ctx, input.Scope.Normalize(), strings.TrimSpace(input.ChangeID))
	if err != nil {
		return coremaestro.VerificationReport{}, err
	}
	report := coremaestro.VerificationReport{ID: s.newID(), Scope: change.Scope, Actor: input.Actor, ChangeID: change.ID, TaskID: input.TaskID, Status: input.Status, Summary: strings.TrimSpace(input.Summary), Evidence: input.Evidence, CreatedAt: s.now().UTC(), Version: 1}
	if err := report.Validate(); err != nil {
		return coremaestro.VerificationReport{}, err
	}
	event := s.verificationEvent(report, "verification.recorded", input.CorrelationID)
	if err := s.repository.SaveVerificationReport(ctx, report, []coremaestro.EventEnvelope{event}); err != nil {
		return coremaestro.VerificationReport{}, err
	}
	if report.Status == coremaestro.VerificationPassed {
		reports, err := s.repository.ListVerificationReports(ctx, change.Scope, change.ID)
		if err != nil {
			return coremaestro.VerificationReport{}, err
		}
		if allVerificationsPassed(reports) && change.Status != coremaestro.ChangeVerified {
			change.Status, change.Version = coremaestro.ChangeVerified, change.Version+1
			if err := s.repository.UpdateEngineeringChange(ctx, change, change.Version-1, []coremaestro.EventEnvelope{s.changeEvent(change, input.Actor, "engineering_change.verified", input.CorrelationID, nil)}); err != nil {
				return coremaestro.VerificationReport{}, err
			}
		}
	}
	return report, nil
}

type DeliverChangeInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	ChangeID      string
	CorrelationID string
}

func (s *EngineeringDeliveryService) Deliver(ctx context.Context, input DeliverChangeInput) (coremaestro.EngineeringDelivery, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	change, err := s.repository.GetEngineeringChange(ctx, input.Scope.Normalize(), strings.TrimSpace(input.ChangeID))
	if err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	if change.Status != coremaestro.ChangeVerified {
		return coremaestro.EngineeringDelivery{}, coremaestro.ErrInvalidTransition
	}
	reports, err := s.repository.ListVerificationReports(ctx, change.Scope, change.ID)
	if err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	if !allVerificationsPassed(reports) {
		return coremaestro.EngineeringDelivery{}, coremaestro.ErrInvalidTransition
	}
	if s.policy != nil {
		decision, err := s.policy.DecideDelivery(ctx, change, reports)
		if err != nil {
			return coremaestro.EngineeringDelivery{}, fmt.Errorf("decide engineering delivery policy: %w", err)
		}
		if strings.TrimSpace(decision.Rule) == "" {
			decision.Rule = "engineering_delivery_policy"
		}
		if strings.TrimSpace(decision.Summary) == "" {
			decision.Summary = "engineering delivery policy evaluated"
		}
		record := coremaestro.Decision{ID: s.newID(), Scope: change.Scope, Actor: input.Actor, ObjectiveID: change.ObjectiveID, PlanID: change.PlanID, TaskID: change.TaskID, Rule: decision.Rule, Reason: decision.Summary, Outcome: "allowed", CreatedAt: s.now().UTC(), Version: 1}
		if decision.ApprovalRequired {
			record.Outcome = "approval_required"
		}
		if err := s.repository.SaveDecision(ctx, record, []coremaestro.EventEnvelope{s.deliveryDecisionEvent(record, input.CorrelationID)}); err != nil {
			return coremaestro.EngineeringDelivery{}, err
		}
		if decision.ApprovalRequired {
			return coremaestro.EngineeringDelivery{}, coremaestro.ErrInvalidTransition
		}
	}
	receipt, err := s.gateway.Deliver(ctx, change)
	if err != nil {
		return coremaestro.EngineeringDelivery{}, fmt.Errorf("deliver engineering change: %w", err)
	}
	if err := receipt.Validate(); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	now := s.now().UTC()
	delivery := coremaestro.EngineeringDelivery{ID: s.newID(), Scope: change.Scope, Actor: input.Actor, ChangeID: change.ID, ExternalRef: receipt.ExternalRef, CIRef: receipt.CIRef, ReviewRef: receipt.ReviewRef, Status: coremaestro.DeliverySubmitted, MergeDecision: coremaestro.MergePending, CreatedAt: now, UpdatedAt: now, Version: 1}
	if err := delivery.Validate(); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	if err := s.repository.SaveEngineeringDelivery(ctx, delivery, []coremaestro.EventEnvelope{s.deliveryEvent(delivery, "engineering_delivery.submitted", input.CorrelationID)}); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	change.Status, change.DeliveryRef, change.MergeDecision, change.Version = coremaestro.ChangeDelivered, delivery.ExternalRef, coremaestro.MergePending, change.Version+1
	if err := s.repository.UpdateEngineeringChange(ctx, change, change.Version-1, []coremaestro.EventEnvelope{s.changeEvent(change, input.Actor, "engineering_change.delivered", input.CorrelationID, map[string]any{"delivery_id": delivery.ID})}); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	return delivery, nil
}

type DeliveryFeedbackInput struct {
	Scope         coreworkspace.Context
	Actor         coremaestro.Actor
	DeliveryID    string
	Status        coremaestro.DeliveryStatus
	MergeDecision coremaestro.MergeDecision
	RollbackRef   string
	CorrelationID string
}

func (s *EngineeringDeliveryService) ApplyFeedback(ctx context.Context, input DeliveryFeedbackInput) (coremaestro.EngineeringDelivery, error) {
	if err := input.Actor.Validate(); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	delivery, err := s.repository.GetEngineeringDelivery(ctx, input.Scope.Normalize(), strings.TrimSpace(input.DeliveryID))
	if err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	if input.Status == coremaestro.DeliveryMerged && (delivery.Status != coremaestro.DeliveryApproved || input.MergeDecision != coremaestro.MergeApproved) {
		return coremaestro.EngineeringDelivery{}, coremaestro.ErrInvalidTransition
	}
	delivery.Status, delivery.MergeDecision, delivery.RollbackRef = input.Status, input.MergeDecision, strings.TrimSpace(input.RollbackRef)
	delivery.UpdatedAt, delivery.Version = s.now().UTC(), delivery.Version+1
	if err := delivery.Validate(); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	if err := s.repository.UpdateEngineeringDelivery(ctx, delivery, delivery.Version-1, []coremaestro.EventEnvelope{s.deliveryEvent(delivery, "engineering_delivery.feedback", input.CorrelationID)}); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	change, err := s.repository.GetEngineeringChange(ctx, delivery.Scope, delivery.ChangeID)
	if err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	change.MergeDecision = delivery.MergeDecision
	if delivery.Status == coremaestro.DeliveryMerged && delivery.MergeDecision == coremaestro.MergeApproved {
		change.Status = coremaestro.ChangeMerged
	}
	if delivery.Status == coremaestro.DeliveryRolledBack || delivery.MergeDecision == coremaestro.MergeRolledBack {
		change.Status, change.RollbackRef = coremaestro.ChangeRolledBack, delivery.RollbackRef
	}
	change.Version++
	if err := s.repository.UpdateEngineeringChange(ctx, change, change.Version-1, []coremaestro.EventEnvelope{s.changeEvent(change, input.Actor, "engineering_change.feedback", input.CorrelationID, map[string]any{"delivery_id": delivery.ID})}); err != nil {
		return coremaestro.EngineeringDelivery{}, err
	}
	return delivery, nil
}

func allVerificationsPassed(reports []coremaestro.VerificationReport) bool {
	if len(reports) == 0 {
		return false
	}
	for _, report := range reports {
		if report.Status != coremaestro.VerificationPassed {
			return false
		}
	}
	return true
}

func (s *EngineeringDeliveryService) verificationEvent(report coremaestro.VerificationReport, eventType, correlationID string) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "verification", AggregateID: report.ID, Type: eventType, Scope: report.Scope, Actor: report.Actor, TaskID: report.TaskID, Version: report.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: report.CreatedAt, Data: map[string]any{"change_id": report.ChangeID, "status": report.Status}}
}

func (s *EngineeringDeliveryService) deliveryEvent(delivery coremaestro.EngineeringDelivery, eventType, correlationID string) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "engineering_delivery", AggregateID: delivery.ID, Type: eventType, Scope: delivery.Scope, Actor: delivery.Actor, Version: delivery.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: delivery.UpdatedAt, Data: map[string]any{"change_id": delivery.ChangeID, "status": delivery.Status, "external_ref": delivery.ExternalRef}}
}

func (s *EngineeringDeliveryService) changeEvent(change coremaestro.EngineeringChange, actor coremaestro.Actor, eventType, correlationID string, data map[string]any) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "engineering_change", AggregateID: change.ID, Type: eventType, Scope: change.Scope, Actor: actor, ObjectiveID: change.ObjectiveID, PlanID: change.PlanID, TaskID: change.TaskID, Version: change.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: s.now().UTC(), Data: data}
}

func (s *EngineeringDeliveryService) deliveryDecisionEvent(decision coremaestro.Decision, correlationID string) coremaestro.EventEnvelope {
	return coremaestro.EventEnvelope{ID: s.newID(), SchemaVersion: coremaestro.EventSchemaVersion, AggregateType: "decision", AggregateID: decision.ID, Type: "engineering_delivery.decision", Scope: decision.Scope, Actor: decision.Actor, ObjectiveID: decision.ObjectiveID, PlanID: decision.PlanID, TaskID: decision.TaskID, DecisionID: decision.ID, Version: decision.Version, CorrelationID: nonEmpty(correlationID, s.newID()), OccurredAt: decision.CreatedAt, Data: map[string]any{"outcome": decision.Outcome}}
}
