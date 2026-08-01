package ports

import (
	"context"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type MaestroRepository interface {
	CreateObjective(context.Context, maestro.Objective, []maestro.EventEnvelope) error
	GetObjective(context.Context, coreworkspace.Context, string) (maestro.Objective, error)
	ListObjectives(context.Context, coreworkspace.Context, string, int) ([]maestro.Objective, string, error)
	UpdateObjective(context.Context, maestro.Objective, int64, []maestro.EventEnvelope) error
	SavePlan(context.Context, maestro.Objective, int64, maestro.Plan, []maestro.EventEnvelope) error
	UpdatePlan(context.Context, maestro.Plan, int64, []maestro.EventEnvelope) error
	GetPlan(context.Context, coreworkspace.Context, string) (maestro.Plan, error)
	ListPlans(context.Context, coreworkspace.Context, string) ([]maestro.Plan, error)
	SaveAssignment(context.Context, maestro.AgentAssignment, []maestro.EventEnvelope) error
	GetAssignment(context.Context, coreworkspace.Context, string) (maestro.AgentAssignment, error)
	UpdateAssignment(context.Context, maestro.AgentAssignment, int64, []maestro.EventEnvelope) error
	SaveDecision(context.Context, maestro.Decision, []maestro.EventEnvelope) error
	SaveEvaluation(context.Context, maestro.Objective, int64, maestro.Evaluation, []maestro.EventEnvelope) error
	SaveEngineeringChange(context.Context, maestro.EngineeringChange, []maestro.EventEnvelope) error
	GetEngineeringChange(context.Context, coreworkspace.Context, string) (maestro.EngineeringChange, error)
	UpdateEngineeringChange(context.Context, maestro.EngineeringChange, int64, []maestro.EventEnvelope) error
	SaveVerificationReport(context.Context, maestro.VerificationReport, []maestro.EventEnvelope) error
	ListVerificationReports(context.Context, coreworkspace.Context, string) ([]maestro.VerificationReport, error)
	SaveEngineeringDelivery(context.Context, maestro.EngineeringDelivery, []maestro.EventEnvelope) error
	GetEngineeringDelivery(context.Context, coreworkspace.Context, string) (maestro.EngineeringDelivery, error)
	UpdateEngineeringDelivery(context.Context, maestro.EngineeringDelivery, int64, []maestro.EventEnvelope) error
	ReadEvents(context.Context, coreworkspace.Context, string, int) ([]maestro.EventEnvelope, string, error)
	ReadOutbox(context.Context, string, int) ([]maestro.EventEnvelope, error)
	AcknowledgeOutbox(context.Context, string, string) error
}

type MaestroPlanner interface {
	Plan(context.Context, maestro.Objective) ([]maestro.Task, error)
}

type MaestroPolicy interface {
	Decide(context.Context, maestro.Objective) (maestro.PolicyDecision, error)
}

type MaestroEvaluator interface {
	Evaluate(context.Context, maestro.Objective, string) (maestro.Evaluation, error)
}

type MaestroEventSink interface {
	Publish(context.Context, maestro.EventEnvelope) error
}

type MaestroTaskDelegator interface {
	Delegate(context.Context, maestro.Task, maestro.AgentAssignment) (maestro.DelegationReference, error)
	Cancel(context.Context, maestro.Task, maestro.AgentAssignment, maestro.DelegationReference) error
}

type EngineeringDeliveryGateway interface {
	Deliver(context.Context, maestro.EngineeringChange) (maestro.DeliveryReceipt, error)
}

type EngineeringDeliveryPolicy interface {
	DecideDelivery(context.Context, maestro.EngineeringChange, []maestro.VerificationReport) (maestro.PolicyDecision, error)
}
