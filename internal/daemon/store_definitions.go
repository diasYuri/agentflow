package daemon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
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
