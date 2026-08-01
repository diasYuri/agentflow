package session

import (
	"context"
	"fmt"
	"strings"

	appmaestro "github.com/diasYuri/agentflow/internal/app/maestro"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
)

type Delegator struct {
	sessions *appmaestro.SessionService
}

func NewDelegator(sessions *appmaestro.SessionService) (*Delegator, error) {
	if sessions == nil {
		return nil, fmt.Errorf("session service is required")
	}
	return &Delegator{sessions: sessions}, nil
}

func (d *Delegator) Delegate(ctx context.Context, task coremaestro.Task, assignment coremaestro.AgentAssignment) (coremaestro.DelegationReference, error) {
	if task.Strategy != coremaestro.TaskStrategySubagent {
		return coremaestro.DelegationReference{}, fmt.Errorf("subagent delegator requires subagent task strategy")
	}
	parentID := strings.TrimSpace(task.ParentSessionID)
	if parentID == "" {
		return coremaestro.DelegationReference{}, fmt.Errorf("subagent task parent session id is required")
	}
	session, err := d.sessions.CreateSubagentSession(ctx, appmaestro.CreateSubagentSessionInput{Scope: assignment.Scope, Actor: assignment.Actor, ParentSessionID: parentID})
	if err != nil {
		return coremaestro.DelegationReference{}, err
	}
	return coremaestro.DelegationReference{SessionID: session.ID}, nil
}

func (d *Delegator) Cancel(ctx context.Context, _ coremaestro.Task, assignment coremaestro.AgentAssignment, reference coremaestro.DelegationReference) error {
	if strings.TrimSpace(reference.SessionID) == "" {
		return nil
	}
	_, err := d.sessions.CloseSession(ctx, appmaestro.CloseSessionInput{Scope: assignment.Scope, SessionID: reference.SessionID, Actor: assignment.Actor})
	return err
}
