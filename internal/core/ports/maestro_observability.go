package ports

import (
	"context"
	"time"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type MaestroObservabilityRepository interface {
	SaveTrace(context.Context, maestro.Trace) error
	ListTraces(context.Context, coreworkspace.Context, time.Time, time.Time) ([]maestro.Trace, error)
	SaveScorecard(context.Context, maestro.Scorecard) error
	ListScorecards(context.Context, coreworkspace.Context, string) ([]maestro.Scorecard, error)
	SaveEvaluationRecord(context.Context, maestro.Evaluation) error
	ListEvaluationRecords(context.Context, coreworkspace.Context, string) ([]maestro.Evaluation, error)
	SaveEvaluationDataset(context.Context, maestro.EvaluationDataset) error
	GetEvaluationDataset(context.Context, coreworkspace.Context, string) (maestro.EvaluationDataset, error)
	SaveReplay(context.Context, maestro.Replay) error
	GetReplay(context.Context, coreworkspace.Context, string) (maestro.Replay, error)
	SaveHarnessChangeProposal(context.Context, maestro.HarnessChangeProposal) error
	UpdateHarnessChangeProposal(context.Context, maestro.HarnessChangeProposal, int64) error
	SaveRoutingDecision(context.Context, maestro.RoutingDecision) error
	ListRoutingDecisions(context.Context, coreworkspace.Context, string, int) ([]maestro.RoutingDecision, error)
	PurgeTracesBefore(context.Context, time.Time) error
}

type MaestroRouter interface {
	Route(context.Context, maestro.RoutingDecision, maestro.RoutingPolicy) (maestro.RoutingDecision, error)
}
