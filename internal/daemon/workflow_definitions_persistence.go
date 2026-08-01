package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *WorkflowDefinitionService) lookupRecord(ctx context.Context, ref string) (WorkflowDefinitionRecord, error) {
	return s.lookupRecordInWorkspace(ctx, coreworkspace.Context{}, ref)
}

func (s *WorkflowDefinitionService) lookupRecordInWorkspace(ctx context.Context, scope coreworkspace.Context, ref string) (WorkflowDefinitionRecord, error) {
	if s == nil || s.store == nil {
		return WorkflowDefinitionRecord{}, fmt.Errorf("workflow definition store is not configured")
	}
	name := strings.TrimSpace(ref)
	if name == "" {
		return WorkflowDefinitionRecord{}, fmt.Errorf("workflow definition ref is required")
	}
	record, err := s.store.GetWorkflowDefinitionInScope(ctx, scope, name)
	if err == nil {
		return record, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return WorkflowDefinitionRecord{}, err
	}
	record, err = s.store.GetWorkflowDefinitionByNameInScope(ctx, scope, name)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	return record, nil
}

func (s *WorkflowDefinitionService) getRecordByID(ctx context.Context, id string) (WorkflowDefinitionRecord, error) {
	return s.getRecordByIDInWorkspace(ctx, coreworkspace.Context{}, id)
}

func (s *WorkflowDefinitionService) getRecordByIDInWorkspace(ctx context.Context, scope coreworkspace.Context, id string) (WorkflowDefinitionRecord, error) {
	if s == nil || s.store == nil {
		return WorkflowDefinitionRecord{}, fmt.Errorf("workflow definition store is not configured")
	}
	record, err := s.store.GetWorkflowDefinitionInScope(ctx, scope, strings.TrimSpace(id))
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	return record, nil
}

func (s *WorkflowDefinitionService) definitionFromRecord(record WorkflowDefinitionRecord) (WorkflowDefinition, error) {
	record.WorkspaceID = normalizeDefinitionWorkspace(record.WorkspaceID)
	var spec workflow.WorkflowSpec
	if err := json.Unmarshal([]byte(record.SpecJSON), &spec); err != nil {
		return WorkflowDefinition{}, fmt.Errorf("unmarshal workflow definition %q: %w", record.ID, err)
	}
	return workflowDefinitionFromRecord(record, spec)
}

func (s *WorkflowDefinitionService) summaryFromRecord(record WorkflowDefinitionRecord) (WorkflowDefinitionSummary, error) {
	var spec workflow.WorkflowSpec
	if err := json.Unmarshal([]byte(record.SpecJSON), &spec); err != nil {
		return WorkflowDefinitionSummary{}, fmt.Errorf("unmarshal workflow definition %q: %w", record.ID, err)
	}
	return WorkflowDefinitionSummary{
		ID:          record.ID,
		WorkspaceID: normalizeDefinitionWorkspace(record.WorkspaceID),
		ProjectID:   normalizeDefinitionProject(record.ProjectID),
		Name:        record.Name,
		Version:     spec.Version,
		Description: spec.Description,
		CreatedAt:   record.CreatedAt,
		UpdatedAt:   record.UpdatedAt,
	}, nil
}

func insertWorkflowDefinitionTx(ctx context.Context, tx *sql.Tx, record WorkflowDefinitionRecord) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO workflow_definitions (id, workspace_id, project_id, name, spec_json, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		record.ID,
		normalizeDefinitionWorkspace(record.WorkspaceID),
		normalizeDefinitionProject(record.ProjectID),
		record.Name,
		record.SpecJSON,
		record.CreatedAt.UTC().Format(time.RFC3339Nano),
		record.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return translateWorkflowDefinitionDBError(err)
	}
	return nil
}

func updateWorkflowDefinitionTx(ctx context.Context, tx *sql.Tx, record WorkflowDefinitionRecord) error {
	_, err := tx.ExecContext(ctx, `
UPDATE workflow_definitions
SET name = ?, spec_json = ?, updated_at = ?
WHERE id = ? AND workspace_id = ? AND project_id = ?`,
		record.Name,
		record.SpecJSON,
		record.UpdatedAt.UTC().Format(time.RFC3339Nano),
		record.ID,
		normalizeDefinitionWorkspace(record.WorkspaceID),
		normalizeDefinitionProject(record.ProjectID),
	)
	if err != nil {
		return translateWorkflowDefinitionDBError(err)
	}
	return nil
}

func deleteWorkflowDefinitionTx(ctx context.Context, tx *sql.Tx, record WorkflowDefinitionRecord) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM workflow_definitions WHERE id = ? AND workspace_id = ? AND project_id = ?`, record.ID, normalizeDefinitionWorkspace(record.WorkspaceID), normalizeDefinitionProject(record.ProjectID))
	if err != nil {
		return err
	}
	return nil
}

func normalizeDefinitionScope(scope coreworkspace.Context) (coreworkspace.Context, error) {
	scope = scope.Normalize()
	if err := scope.Validate(); err != nil {
		return coreworkspace.Context{}, fmt.Errorf("invalid workspace context: %w", err)
	}
	return scope, nil
}

func workflowDefinitionFromRecord(record WorkflowDefinitionRecord, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	definition, err := workflowDefinitionFromSpec(record.ID, record.Name, spec, record.CreatedAt, record.UpdatedAt)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	definition.WorkspaceID = normalizeDefinitionWorkspace(record.WorkspaceID)
	definition.ProjectID = normalizeDefinitionProject(record.ProjectID)
	return definition, nil
}

func translateWorkflowDefinitionDBError(err error) error {
	if err == nil {
		return nil
	}
	if isSQLiteUniqueConstraint(err) {
		return fmt.Errorf("%w: %v", ErrWorkflowDefinitionConflict, err)
	}
	return err
}

func isSQLiteUniqueConstraint(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") || strings.Contains(msg, "constraint failed")
}
