package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *SQLiteRunStore) LoadWorkflowDefinitions(ctx context.Context) ([]WorkflowDefinitionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at
FROM workflow_definitions
ORDER BY updated_at DESC, created_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records, err := scanWorkflowDefinitionRowsList(rows)
	if err != nil {
		return nil, err
	}
	return records, rows.Err()
}

func (s *SQLiteRunStore) GetWorkflowDefinition(ctx context.Context, id string) (WorkflowDefinitionRecord, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at
FROM workflow_definitions
WHERE id = ?`, strings.TrimSpace(id))
	return scanWorkflowDefinitionRecord(row)
}

func (s *SQLiteRunStore) GetWorkflowDefinitionByName(ctx context.Context, name string) (WorkflowDefinitionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at
FROM workflow_definitions
WHERE name = ?
ORDER BY updated_at DESC, created_at DESC
LIMIT 2`, strings.TrimSpace(name))
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	defer rows.Close()

	records, err := scanWorkflowDefinitionRowsList(rows)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	if err := rows.Err(); err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	switch len(records) {
	case 0:
		return WorkflowDefinitionRecord{}, os.ErrNotExist
	case 1:
		return records[0], nil
	default:
		return WorkflowDefinitionRecord{}, fmt.Errorf("duplicate workflow definition name %q", name)
	}
}

func (s *SQLiteRunStore) LoadWorkflowDefinitionsInWorkspace(ctx context.Context, workspaceID string) ([]WorkflowDefinitionRecord, error) {
	return s.LoadWorkflowDefinitionsInScope(ctx, coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(workspaceID)})
}

func (s *SQLiteRunStore) LoadWorkflowDefinitionsInScope(ctx context.Context, scope coreworkspace.Context) ([]WorkflowDefinitionRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at, workspace_id, project_id
FROM workflow_definitions
WHERE workspace_id = ? AND project_id = ?
ORDER BY updated_at DESC, created_at DESC, name ASC`, normalizeDefinitionWorkspace(string(scope.WorkspaceID)), normalizeDefinitionProject(string(scope.ProjectID)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []WorkflowDefinitionRecord
	for rows.Next() {
		record, err := scanWorkflowDefinitionScopedRows(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (s *SQLiteRunStore) GetWorkflowDefinitionInWorkspace(ctx context.Context, workspaceID, id string) (WorkflowDefinitionRecord, error) {
	return s.GetWorkflowDefinitionInScope(ctx, coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(workspaceID)}, id)
}

func (s *SQLiteRunStore) GetWorkflowDefinitionInScope(ctx context.Context, scope coreworkspace.Context, id string) (WorkflowDefinitionRecord, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at, workspace_id, project_id
FROM workflow_definitions
WHERE id = ? AND workspace_id = ? AND project_id = ?`, strings.TrimSpace(id), normalizeDefinitionWorkspace(string(scope.WorkspaceID)), normalizeDefinitionProject(string(scope.ProjectID)))
	return scanWorkflowDefinitionScopedRecord(row)
}

func (s *SQLiteRunStore) GetWorkflowDefinitionByNameInWorkspace(ctx context.Context, workspaceID, name string) (WorkflowDefinitionRecord, error) {
	return s.GetWorkflowDefinitionByNameInScope(ctx, coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(workspaceID)}, name)
}

func (s *SQLiteRunStore) GetWorkflowDefinitionByNameInScope(ctx context.Context, scope coreworkspace.Context, name string) (WorkflowDefinitionRecord, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT id, name, spec_json, created_at, updated_at, workspace_id, project_id
FROM workflow_definitions
WHERE name = ? AND workspace_id = ? AND project_id = ?`, strings.TrimSpace(name), normalizeDefinitionWorkspace(string(scope.WorkspaceID)), normalizeDefinitionProject(string(scope.ProjectID)))
	return scanWorkflowDefinitionScopedRecord(row)
}

func scanWorkflowDefinitionRowsList(rows *sql.Rows) ([]WorkflowDefinitionRecord, error) {
	var records []WorkflowDefinitionRecord
	for rows.Next() {
		record, err := scanWorkflowDefinitionRows(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func scanWorkflowDefinitionRecord(row rowScanner) (WorkflowDefinitionRecord, error) {
	var record WorkflowDefinitionRecord
	var createdAt, updatedAt string
	if err := row.Scan(&record.ID, &record.Name, &record.SpecJSON, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkflowDefinitionRecord{}, os.ErrNotExist
		}
		return WorkflowDefinitionRecord{}, err
	}
	parsedCreatedAt, err := parseSQLiteTimestamp("created_at", "workflow definition", record.ID, createdAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	parsedUpdatedAt, err := parseSQLiteTimestamp("updated_at", "workflow definition", record.ID, updatedAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	record.CreatedAt = parsedCreatedAt
	record.UpdatedAt = parsedUpdatedAt
	return record, nil
}

func scanWorkflowDefinitionRows(rows *sql.Rows) (WorkflowDefinitionRecord, error) {
	var record WorkflowDefinitionRecord
	var createdAt, updatedAt string
	if err := rows.Scan(&record.ID, &record.Name, &record.SpecJSON, &createdAt, &updatedAt); err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	parsedCreatedAt, err := parseSQLiteTimestamp("created_at", "workflow definition", record.ID, createdAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	parsedUpdatedAt, err := parseSQLiteTimestamp("updated_at", "workflow definition", record.ID, updatedAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	record.CreatedAt = parsedCreatedAt
	record.UpdatedAt = parsedUpdatedAt
	return record, nil
}

func scanWorkflowDefinitionScopedRecord(row rowScanner) (WorkflowDefinitionRecord, error) {
	var record WorkflowDefinitionRecord
	var createdAt, updatedAt string
	if err := row.Scan(&record.ID, &record.Name, &record.SpecJSON, &createdAt, &updatedAt, &record.WorkspaceID, &record.ProjectID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkflowDefinitionRecord{}, os.ErrNotExist
		}
		return WorkflowDefinitionRecord{}, err
	}
	return finalizeWorkflowDefinitionRecord(record, createdAt, updatedAt)
}

func scanWorkflowDefinitionScopedRows(rows *sql.Rows) (WorkflowDefinitionRecord, error) {
	var record WorkflowDefinitionRecord
	var createdAt, updatedAt string
	if err := rows.Scan(&record.ID, &record.Name, &record.SpecJSON, &createdAt, &updatedAt, &record.WorkspaceID, &record.ProjectID); err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	return finalizeWorkflowDefinitionRecord(record, createdAt, updatedAt)
}

func finalizeWorkflowDefinitionRecord(record WorkflowDefinitionRecord, createdAt, updatedAt string) (WorkflowDefinitionRecord, error) {
	parsedCreatedAt, err := parseSQLiteTimestamp("created_at", "workflow definition", record.ID, createdAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	parsedUpdatedAt, err := parseSQLiteTimestamp("updated_at", "workflow definition", record.ID, updatedAt)
	if err != nil {
		return WorkflowDefinitionRecord{}, err
	}
	record.CreatedAt = parsedCreatedAt
	record.UpdatedAt = parsedUpdatedAt
	record.WorkspaceID = normalizeDefinitionWorkspace(record.WorkspaceID)
	record.ProjectID = normalizeDefinitionProject(record.ProjectID)
	return record, nil
}

func normalizeDefinitionWorkspace(workspaceID string) string {
	if workspaceID = strings.TrimSpace(workspaceID); workspaceID == "" {
		return "default"
	}
	return workspaceID
}

func normalizeDefinitionProject(projectID string) string {
	return strings.TrimSpace(projectID)
}
