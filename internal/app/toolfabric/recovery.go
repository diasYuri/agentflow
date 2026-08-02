package toolfabric

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
)

type RecoveryService struct {
	store     ports.ToolRecoveryStore
	approvals ports.ToolRecoveryApprovalGate
	newID     IDGenerator
	now       Clock
	ttl       time.Duration
}

func NewRecoveryService(store ports.ToolRecoveryStore, approvals ports.ToolRecoveryApprovalGate, newID IDGenerator, now Clock) (*RecoveryService, error) {
	if store == nil || approvals == nil || newID == nil {
		return nil, fmt.Errorf("recovery service dependencies are required")
	}
	if now == nil {
		now = time.Now
	}
	return &RecoveryService{store: store, approvals: approvals, newID: newID, now: now, ttl: 15 * time.Minute}, nil
}

func (s *RecoveryService) Get(ctx context.Context, policy coretool.PolicyContext, id string) (coretool.Incident, error) {
	if err := policy.Validate(); err != nil {
		return coretool.Incident{}, err
	}
	if strings.TrimSpace(id) == "" {
		return coretool.Incident{}, fmt.Errorf("incident id is required")
	}
	return s.store.GetToolIncident(ctx, policy, id)
}

func (s *RecoveryService) List(ctx context.Context, policy coretool.PolicyContext, limit int) ([]coretool.Incident, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	return s.store.ListToolIncidents(ctx, policy, limit)
}

func (s *RecoveryService) RequestApproval(ctx context.Context, policy coretool.PolicyContext, incidentID string, action coretool.RecoveryAction, recovery coretool.RecoveryPolicy) (coretool.RecoveryApproval, error) {
	if action != coretool.RecoveryRollback && action != coretool.RecoveryReplan {
		return coretool.RecoveryApproval{}, fmt.Errorf("recovery approval only supports rollback or replan")
	}
	incident, err := s.Get(ctx, policy, incidentID)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	recovery = recovery.Normalize()
	if action == coretool.RecoveryRollback && !recovery.RollbackRequiresApproval {
		return coretool.RecoveryApproval{}, fmt.Errorf("rollback does not require approval")
	}
	if action == coretool.RecoveryReplan && !recovery.ReplanRequiresApproval {
		return coretool.RecoveryApproval{}, fmt.Errorf("replan does not require approval")
	}
	digest, err := coretool.RecoveryActionDigest(incident, action)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	approval := coretool.RecoveryApproval{ID: s.newID(), IncidentID: incident.ID, Action: action, ActionDigest: digest, Context: incident.Context, Status: coretool.ApprovalPending, ExpiresAt: s.now().UTC().Add(s.ttl)}
	return s.approvals.RequestToolRecoveryApproval(ctx, approval)
}

func (s *RecoveryService) Approve(ctx context.Context, policy coretool.PolicyContext, approvalID string) (coretool.RecoveryApproval, error) {
	if err := policy.Validate(); err != nil {
		return coretool.RecoveryApproval{}, err
	}
	approval, err := s.approvals.GetToolRecoveryApproval(ctx, approvalID)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if _, err := s.store.GetToolIncident(ctx, policy, approval.IncidentID); err != nil {
		return coretool.RecoveryApproval{}, err
	}
	return s.approvals.ApproveToolRecoveryApproval(ctx, approvalID, policy.Actor.ID)
}

func (s *RecoveryService) ConsumeApproval(ctx context.Context, policy coretool.PolicyContext, approvalID, incidentID string, action coretool.RecoveryAction) (coretool.RecoveryApproval, error) {
	incident, err := s.Get(ctx, policy, incidentID)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	return s.approvals.ConsumeToolRecoveryApproval(ctx, approvalID, incident, action)
}
