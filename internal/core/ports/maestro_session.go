package ports

import (
	"context"
	"errors"

	"github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

var ErrProviderSessionInvalid = errors.New("provider session is invalid")

type HarnessSessionRepository interface {
	CreateHarnessSession(context.Context, maestro.HarnessSession, []maestro.EventEnvelope) error
	GetHarnessSession(context.Context, coreworkspace.Context, string) (maestro.HarnessSession, error)
	UpdateHarnessSession(context.Context, maestro.HarnessSession, int64, []maestro.EventEnvelope) error
	CreateHarnessTurn(context.Context, maestro.HarnessTurn, []maestro.EventEnvelope) error
	UpdateHarnessTurn(context.Context, maestro.HarnessTurn, int64, []maestro.EventEnvelope) error
	ListHarnessTurns(context.Context, coreworkspace.Context, string) ([]maestro.HarnessTurn, error)
}

type ContextRequest struct {
	Scope       coreworkspace.Context
	Objective   maestro.Objective
	Session     maestro.HarnessSession
	TurnInput   string
	BudgetToken int
}

type ContextHistory interface {
	History(context.Context, ContextRequest) ([]maestro.ContextItem, error)
}

type ContextKnowledge interface {
	Retrieve(context.Context, ContextRequest) ([]maestro.ContextItem, error)
}

type ProviderTurnRequest struct {
	Provider        string
	Model           string
	NativeSessionID string
	Prompt          string
	Metadata        map[string]any
}

type ProviderTurnResult struct {
	Text            string
	OutputReference string
	NativeSessionID string
	Events          []maestro.TurnEvent
	Usage           *Usage
	CostUSD         float64
}

type ProviderTurnAdapter interface {
	RunTurn(context.Context, ProviderTurnRequest) (ProviderTurnResult, error)
}
