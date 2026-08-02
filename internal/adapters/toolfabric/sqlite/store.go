package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	_ "modernc.org/sqlite"
)

type Store struct {
	db       *sql.DB
	newID    func() string
	now      func() time.Time
	grantTTL time.Duration
}

func NewStore(ctx context.Context, db *sql.DB, newID func() string, now func() time.Time) (*Store, error) {
	if db == nil || newID == nil {
		return nil, fmt.Errorf("tool fabric sqlite db and id generator are required")
	}
	if now == nil {
		now = time.Now
	}
	store := &Store{db: db, newID: newID, now: now, grantTTL: time.Minute}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("create tool fabric schema: %w", err)
	}
	if err := ensureFailureClassColumn(ctx, db); err != nil {
		return nil, fmt.Errorf("migrate tool fabric schema: %w", err)
	}
	return store, nil
}

func (s *Store) FindToolInvocationByIdempotency(ctx context.Context, policy coretool.PolicyContext, key string) (coretool.Invocation, error) {
	return s.find(ctx, `WHERE workspace_id = ? AND project_id = ? AND actor_id = ? AND session_id = ? AND task_id = ? AND idempotency_key = ?`, append(scopeArgs(policy), key)...)
}

func (s *Store) GetToolInvocation(ctx context.Context, policy coretool.PolicyContext, id string) (coretool.Invocation, error) {
	return s.find(ctx, `WHERE id = ? AND workspace_id = ? AND project_id = ? AND actor_id = ? AND session_id = ? AND task_id = ?`, append([]any{id}, scopeArgs(policy)...)...)
}

func (s *Store) GetToolInvocationForApproval(ctx context.Context, policy coretool.PolicyContext, id string) (coretool.Invocation, error) {
	scope := policy.Scope.Normalize()
	return s.find(ctx, `WHERE id = ? AND workspace_id = ? AND project_id = ? AND session_id = ? AND task_id = ?`, id, scope.WorkspaceID, scope.ProjectID, policy.SessionID, policy.TaskID)
}

func (s *Store) find(ctx context.Context, where string, args ...any) (coretool.Invocation, error) {
	row := s.db.QueryRowContext(ctx, invocationSelect+where, args...)
	invocation, err := scanInvocation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return coretool.Invocation{}, coretool.ErrInvocationNotFound
	}
	return invocation, err
}

func (s *Store) CreateToolInvocation(ctx context.Context, invocation coretool.Invocation) error {
	if err := invocation.Validate(); err != nil {
		return err
	}
	resultPayload, artifact, failureKind, failureMessage := invocationData(invocation)
	scope := invocation.Context.Scope.Normalize()
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_fabric_invocations (
	id, workspace_id, project_id, actor_id, actor_kind, session_id, task_id, correlation_id, descriptor_name, descriptor_version,
	input, action_digest, idempotency_key, status, policy_id, policy_version, approval_id, grant_id, result_payload, artifact,
	result_masked, failure_kind, failure_class, failure_message, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		invocation.ID, scope.WorkspaceID, scope.ProjectID, invocation.Context.Actor.ID, invocation.Context.Actor.Kind, invocation.Context.SessionID, invocation.Context.TaskID, invocation.Context.CorrelationID,
		invocation.DescriptorName, invocation.DescriptorVersion, string(invocation.Input), invocation.ActionDigest, invocation.IdempotencyKey, invocation.Status, invocation.PolicyID, invocation.PolicyVersion,
		nullable(invocation.ApprovalID), nullable(invocation.GrantID), nullable(resultPayload), nullable(artifact), resultMasked(invocation.Result), nullable(failureKind), nullable(failureClass(invocation)), nullable(failureMessage), stamp(invocation.CreatedAt), stamp(invocation.UpdatedAt))
	return err
}

func (s *Store) UpdateToolInvocation(ctx context.Context, invocation coretool.Invocation) error {
	resultPayload, artifact, failureKind, failureMessage := invocationData(invocation)
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_invocations SET status = ?, approval_id = ?, grant_id = ?, result_payload = ?, artifact = ?, result_masked = ?, failure_kind = ?, failure_class = ?, failure_message = ?, updated_at = ? WHERE id = ?`,
		invocation.Status, nullable(invocation.ApprovalID), nullable(invocation.GrantID), nullable(resultPayload), nullable(artifact), resultMasked(invocation.Result), nullable(failureKind), nullable(failureClass(invocation)), nullable(failureMessage), stamp(invocation.UpdatedAt), invocation.ID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return coretool.ErrInvocationNotFound
	}
	return nil
}

func (s *Store) AppendToolEvent(ctx context.Context, event coretool.Event) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_fabric_events (invocation_id, type, status, correlation_id, occurred_at) VALUES (?, ?, ?, ?, ?)`, event.InvocationID, event.Type, event.Status, nullable(event.CorrelationID), stamp(event.OccurredAt))
	return err
}

func (s *Store) RequestToolApproval(ctx context.Context, approval coretool.Approval) (coretool.Approval, error) {
	if approval.ID == "" || approval.InvocationID == "" || approval.ActionDigest == "" || !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.Approval{}, fmt.Errorf("invalid tool approval")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_fabric_approvals (id, invocation_id, action_digest, status, expires_at) VALUES (?, ?, ?, ?, ?)`, approval.ID, approval.InvocationID, approval.ActionDigest, approval.Status, stamp(approval.ExpiresAt))
	if err != nil {
		return coretool.Approval{}, err
	}
	return approval, nil
}

func (s *Store) ApproveToolApproval(ctx context.Context, id, actor string) (coretool.Approval, error) {
	approval, err := s.approval(ctx, id)
	if err != nil {
		return coretool.Approval{}, err
	}
	if !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.Approval{}, coretool.ErrApprovalExpired
	}
	if approval.Status != coretool.ApprovalPending {
		return coretool.Approval{}, coretool.ErrApprovalAlreadyUsed
	}
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_approvals SET status = ?, decided_by = ? WHERE id = ? AND status = ?`, coretool.ApprovalApproved, nullable(actor), id, coretool.ApprovalPending)
	if err != nil {
		return coretool.Approval{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return coretool.Approval{}, err
	}
	if count == 0 {
		return coretool.Approval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status, approval.DecidedBy = coretool.ApprovalApproved, actor
	return approval, nil
}

func (s *Store) GetToolApproval(ctx context.Context, id string) (coretool.Approval, error) {
	return s.approval(ctx, id)
}

func (s *Store) ConsumeToolApproval(ctx context.Context, id string, invocation coretool.Invocation, _ coretool.PolicyContext) (coretool.Approval, error) {
	approval, err := s.approval(ctx, id)
	if err != nil {
		return coretool.Approval{}, err
	}
	if err := approval.ValidFor(invocation, s.now().UTC()); err != nil {
		return coretool.Approval{}, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_approvals SET status = ? WHERE id = ? AND status = ?`, coretool.ApprovalConsumed, id, coretool.ApprovalApproved)
	if err != nil {
		return coretool.Approval{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return coretool.Approval{}, err
	}
	if count == 0 {
		return coretool.Approval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status = coretool.ApprovalConsumed
	return approval, nil
}

func (s *Store) GrantToolAccess(ctx context.Context, invocation coretool.Invocation, descriptor coretool.Descriptor, _ coretool.PolicyDecision) (coretool.SecretGrant, error) {
	grant := coretool.SecretGrant{ID: s.newID(), InvocationID: invocation.ID, Capabilities: []string{descriptor.Capability}, ExpiresAt: s.now().UTC().Add(s.grantTTL)}
	capabilities, err := json.Marshal(grant.Capabilities)
	if err != nil {
		return coretool.SecretGrant{}, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO tool_fabric_grants (id, invocation_id, capabilities, expires_at) VALUES (?, ?, ?, ?)`, grant.ID, grant.InvocationID, string(capabilities), stamp(grant.ExpiresAt))
	if err != nil {
		return coretool.SecretGrant{}, err
	}
	return grant, nil
}

func (s *Store) RevokeToolGrant(ctx context.Context, grant coretool.SecretGrant) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_grants SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, stamp(s.now().UTC()), grant.ID)
	return err
}

func (s *Store) CreateToolIncident(ctx context.Context, incident coretool.Incident) error {
	if err := incident.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(incident)
	if err != nil {
		return err
	}
	scope := incident.Context.Scope.Normalize()
	_, err = s.db.ExecContext(ctx, `INSERT INTO tool_fabric_incidents (id, invocation_id, workspace_id, project_id, actor_id, session_id, task_id, created_at, value_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, incident.ID, incident.InvocationID, scope.WorkspaceID, scope.ProjectID, incident.Context.Actor.ID, incident.Context.SessionID, incident.Context.TaskID, stamp(incident.CreatedAt), string(raw))
	return err
}

func (s *Store) UpdateToolIncident(ctx context.Context, incident coretool.Incident) error {
	if err := incident.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(incident)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_incidents SET value_json = ? WHERE id = ?`, string(raw), incident.ID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return coretool.ErrIncidentNotFound
	}
	return nil
}

func (s *Store) AppendToolRecoveryAttempt(ctx context.Context, attempt coretool.RecoveryAttempt) error {
	if err := attempt.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(attempt)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO tool_fabric_recovery_attempts (id, incident_id, invocation_id, created_at, value_json) VALUES (?, ?, ?, ?, ?)`, attempt.ID, attempt.IncidentID, attempt.InvocationID, stamp(attempt.StartedAt), string(raw))
	return err
}

func (s *Store) GetToolIncident(ctx context.Context, policy coretool.PolicyContext, id string) (coretool.Incident, error) {
	var raw string
	scope := policy.Scope.Normalize()
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM tool_fabric_incidents WHERE id = ? AND workspace_id = ? AND project_id = ? AND actor_id = ? AND session_id = ? AND task_id = ?`, id, scope.WorkspaceID, scope.ProjectID, policy.Actor.ID, policy.SessionID, policy.TaskID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return coretool.Incident{}, coretool.ErrIncidentNotFound
	}
	if err != nil {
		return coretool.Incident{}, err
	}
	var incident coretool.Incident
	if err := json.Unmarshal([]byte(raw), &incident); err != nil {
		return coretool.Incident{}, err
	}
	return incident, nil
}

func (s *Store) ListToolIncidents(ctx context.Context, policy coretool.PolicyContext, limit int) ([]coretool.Incident, error) {
	if limit <= 0 {
		limit = 50
	}
	scope := policy.Scope.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT value_json FROM tool_fabric_incidents WHERE workspace_id = ? AND project_id = ? AND actor_id = ? AND session_id = ? AND task_id = ? ORDER BY created_at LIMIT ?`, scope.WorkspaceID, scope.ProjectID, policy.Actor.ID, policy.SessionID, policy.TaskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	incidents := make([]coretool.Incident, 0)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var incident coretool.Incident
		if err := json.Unmarshal([]byte(raw), &incident); err != nil {
			return nil, err
		}
		incidents = append(incidents, incident)
	}
	return incidents, rows.Err()
}

func (s *Store) PruneToolRecovery(ctx context.Context, before time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_fabric_recovery_approvals WHERE incident_id IN (SELECT id FROM tool_fabric_incidents WHERE created_at < ?)`, stamp(before)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_fabric_recovery_attempts WHERE incident_id IN (SELECT id FROM tool_fabric_incidents WHERE created_at < ?)`, stamp(before)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_fabric_incidents WHERE created_at < ?`, stamp(before)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RequestToolRecoveryApproval(ctx context.Context, approval coretool.RecoveryApproval) (coretool.RecoveryApproval, error) {
	if approval.ID == "" || approval.IncidentID == "" || !approval.Action.Valid() || approval.ActionDigest == "" || !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.RecoveryApproval{}, fmt.Errorf("invalid recovery approval")
	}
	scope := approval.Context.Scope.Normalize()
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_fabric_recovery_approvals (id, incident_id, action, action_digest, workspace_id, project_id, actor_id, actor_kind, session_id, task_id, status, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, approval.ID, approval.IncidentID, approval.Action, approval.ActionDigest, scope.WorkspaceID, scope.ProjectID, approval.Context.Actor.ID, approval.Context.Actor.Kind, approval.Context.SessionID, approval.Context.TaskID, approval.Status, stamp(approval.ExpiresAt))
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	return approval, nil
}

func (s *Store) GetToolRecoveryApproval(ctx context.Context, id string) (coretool.RecoveryApproval, error) {
	return s.recoveryApproval(ctx, id)
}

func (s *Store) ApproveToolRecoveryApproval(ctx context.Context, id, actor string) (coretool.RecoveryApproval, error) {
	approval, err := s.recoveryApproval(ctx, id)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalExpired
	}
	if approval.Status != coretool.ApprovalPending {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalAlreadyUsed
	}
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_recovery_approvals SET status = ?, decided_by = ? WHERE id = ? AND status = ?`, coretool.ApprovalApproved, nullable(actor), id, coretool.ApprovalPending)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if count == 0 {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status, approval.DecidedBy = coretool.ApprovalApproved, actor
	return approval, nil
}

func (s *Store) ConsumeToolRecoveryApproval(ctx context.Context, id string, incident coretool.Incident, action coretool.RecoveryAction) (coretool.RecoveryApproval, error) {
	approval, err := s.recoveryApproval(ctx, id)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if err := approval.ValidFor(incident, action, s.now().UTC()); err != nil {
		return coretool.RecoveryApproval{}, err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE tool_fabric_recovery_approvals SET status = ? WHERE id = ? AND status = ?`, coretool.ApprovalConsumed, id, coretool.ApprovalApproved)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if count == 0 {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status = coretool.ApprovalConsumed
	return approval, nil
}

func (s *Store) recoveryApproval(ctx context.Context, id string) (coretool.RecoveryApproval, error) {
	var approval coretool.RecoveryApproval
	var workspaceID, projectID, actorID, actorKind, sessionID, taskID, action, digest, status, expires string
	var decided sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT incident_id, action, action_digest, workspace_id, project_id, actor_id, actor_kind, session_id, task_id, status, expires_at, decided_by FROM tool_fabric_recovery_approvals WHERE id = ?`, id).Scan(&approval.IncidentID, &action, &digest, &workspaceID, &projectID, &actorID, &actorKind, &sessionID, &taskID, &status, &expires, &decided)
	if errors.Is(err, sql.ErrNoRows) {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalRequired
	}
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	approval.ID, approval.Action, approval.ActionDigest, approval.Status = id, coretool.RecoveryAction(action), digest, coretool.ApprovalStatus(status)
	approval.Context = coretool.PolicyContext{Scope: coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(workspaceID), ProjectID: coreworkspace.ProjectID(projectID)}, Actor: coremaestro.Actor{ID: actorID, Kind: coremaestro.ActorKind(actorKind)}, SessionID: sessionID, TaskID: taskID}
	approval.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return coretool.RecoveryApproval{}, err
	}
	if decided.Valid {
		approval.DecidedBy = decided.String
	}
	return approval, nil
}

func (s *Store) approval(ctx context.Context, id string) (coretool.Approval, error) {
	var approval coretool.Approval
	var expires string
	var decided sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id, invocation_id, action_digest, status, expires_at, decided_by FROM tool_fabric_approvals WHERE id = ?`, id).Scan(&approval.ID, &approval.InvocationID, &approval.ActionDigest, &approval.Status, &expires, &decided)
	if errors.Is(err, sql.ErrNoRows) {
		return coretool.Approval{}, coretool.ErrApprovalRequired
	}
	if err != nil {
		return coretool.Approval{}, err
	}
	approval.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return coretool.Approval{}, err
	}
	if decided.Valid {
		approval.DecidedBy = decided.String
	}
	return approval, nil
}

func scanInvocation(row *sql.Row) (coretool.Invocation, error) {
	var invocation coretool.Invocation
	var workspaceID, projectID, actorID, actorKind, sessionID, taskID, correlationID, input, actionDigest, idempotency, status, policyID, policyVersion, created, updated string
	var approvalID, grantID, resultPayload, artifact, failureKind, failureClass, failureMessage sql.NullString
	var masked int
	err := row.Scan(&invocation.ID, &workspaceID, &projectID, &actorID, &actorKind, &sessionID, &taskID, &correlationID, &invocation.DescriptorName, &invocation.DescriptorVersion, &input, &actionDigest, &idempotency, &status, &policyID, &policyVersion, &approvalID, &grantID, &resultPayload, &artifact, &masked, &failureKind, &failureClass, &failureMessage, &created, &updated)
	if err != nil {
		return coretool.Invocation{}, err
	}
	invocation.Context = coretool.PolicyContext{Scope: coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(workspaceID), ProjectID: coreworkspace.ProjectID(projectID)}, Actor: coremaestro.Actor{ID: actorID, Kind: coremaestro.ActorKind(actorKind)}, SessionID: sessionID, TaskID: taskID, CorrelationID: correlationID}
	invocation.Input, invocation.ActionDigest, invocation.IdempotencyKey, invocation.Status, invocation.PolicyID, invocation.PolicyVersion = json.RawMessage(input), actionDigest, idempotency, coretool.InvocationStatus(status), policyID, policyVersion
	invocation.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return coretool.Invocation{}, err
	}
	invocation.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return coretool.Invocation{}, err
	}
	if approvalID.Valid {
		invocation.ApprovalID = approvalID.String
	}
	if grantID.Valid {
		invocation.GrantID = grantID.String
	}
	if resultPayload.Valid || artifact.Valid {
		invocation.Result = &coretool.Result{Payload: json.RawMessage(resultPayload.String), Masked: masked != 0}
		if artifact.Valid {
			var reference coretool.ArtifactReference
			if err := json.Unmarshal([]byte(artifact.String), &reference); err != nil {
				return coretool.Invocation{}, err
			}
			invocation.Result.Artifact = &reference
		}
	}
	if failureKind.Valid {
		invocation.Failure = &coretool.Failure{Kind: coretool.FailureKind(failureKind.String), Class: coretool.FailureClass(failureClass.String), Message: failureMessage.String}
	}
	return invocation, nil
}

func invocationData(invocation coretool.Invocation) (string, string, string, string) {
	var resultPayload, artifact, failureKind, failureMessage string
	if invocation.Result != nil {
		resultPayload = string(invocation.Result.Payload)
		if invocation.Result.Artifact != nil {
			data, _ := json.Marshal(invocation.Result.Artifact)
			artifact = string(data)
		}
	}
	if invocation.Failure != nil {
		failureKind, failureMessage = string(invocation.Failure.Kind), invocation.Failure.Message
	}
	return resultPayload, artifact, failureKind, failureMessage
}

func failureClass(invocation coretool.Invocation) string {
	if invocation.Failure == nil {
		return ""
	}
	return string(invocation.Failure.Class)
}

func scopeArgs(policy coretool.PolicyContext) []any {
	scope := policy.Scope.Normalize()
	return []any{scope.WorkspaceID, scope.ProjectID, policy.Actor.ID, policy.SessionID, policy.TaskID}
}
func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
func stamp(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
func resultMasked(result *coretool.Result) int {
	if result != nil && result.Masked {
		return 1
	}
	return 0
}

const invocationSelect = `SELECT id, workspace_id, project_id, actor_id, actor_kind, session_id, task_id, correlation_id, descriptor_name, descriptor_version, input, action_digest, idempotency_key, status, policy_id, policy_version, approval_id, grant_id, result_payload, artifact, result_masked, failure_kind, failure_class, failure_message, created_at, updated_at FROM tool_fabric_invocations `

const schema = `
CREATE TABLE IF NOT EXISTS tool_fabric_invocations (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL, actor_id TEXT NOT NULL, actor_kind TEXT NOT NULL, session_id TEXT NOT NULL, task_id TEXT NOT NULL, correlation_id TEXT NOT NULL,
 descriptor_name TEXT NOT NULL, descriptor_version TEXT NOT NULL, input BLOB NOT NULL, action_digest TEXT NOT NULL, idempotency_key TEXT NOT NULL, status TEXT NOT NULL, policy_id TEXT NOT NULL, policy_version TEXT NOT NULL,
 approval_id TEXT, grant_id TEXT, result_payload BLOB, artifact TEXT, result_masked INTEGER NOT NULL DEFAULT 0, failure_kind TEXT, failure_class TEXT, failure_message TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 UNIQUE(workspace_id, project_id, actor_id, session_id, task_id, idempotency_key)
);
CREATE TABLE IF NOT EXISTS tool_fabric_events (id INTEGER PRIMARY KEY AUTOINCREMENT, invocation_id TEXT NOT NULL, type TEXT NOT NULL, status TEXT NOT NULL, correlation_id TEXT, occurred_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tool_fabric_approvals (id TEXT PRIMARY KEY, invocation_id TEXT NOT NULL, action_digest TEXT NOT NULL, status TEXT NOT NULL, expires_at TEXT NOT NULL, decided_by TEXT);
CREATE TABLE IF NOT EXISTS tool_fabric_grants (id TEXT PRIMARY KEY, invocation_id TEXT NOT NULL, capabilities TEXT NOT NULL, expires_at TEXT NOT NULL, revoked_at TEXT);
CREATE TABLE IF NOT EXISTS tool_fabric_incidents (id TEXT PRIMARY KEY, invocation_id TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL, actor_id TEXT NOT NULL, session_id TEXT NOT NULL, task_id TEXT NOT NULL, created_at TEXT NOT NULL, value_json TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_tool_fabric_incidents_scope ON tool_fabric_incidents(workspace_id, project_id, actor_id, session_id, task_id, created_at);
CREATE TABLE IF NOT EXISTS tool_fabric_recovery_attempts (id TEXT PRIMARY KEY, incident_id TEXT NOT NULL, invocation_id TEXT NOT NULL, created_at TEXT NOT NULL, value_json TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tool_fabric_recovery_approvals (id TEXT PRIMARY KEY, incident_id TEXT NOT NULL, action TEXT NOT NULL, action_digest TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL, actor_id TEXT NOT NULL, actor_kind TEXT NOT NULL, session_id TEXT NOT NULL, task_id TEXT NOT NULL, status TEXT NOT NULL, expires_at TEXT NOT NULL, decided_by TEXT);
`

func ensureFailureClassColumn(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `ALTER TABLE tool_fabric_invocations ADD COLUMN failure_class TEXT`)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	return nil
}
