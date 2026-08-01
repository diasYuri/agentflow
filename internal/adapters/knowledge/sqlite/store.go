package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

func Open(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("knowledge sqlite path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store, err := NewStore(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func NewStore(ctx context.Context, db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("knowledge sqlite db is required")
	}
	store := &Store{db: db}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("create knowledge schema: %w", err)
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) CreateKnowledge(ctx context.Context, item coreknowledge.Item) error {
	if err := item.Validate(); err != nil {
		return err
	}
	value, err := json.Marshal(item)
	if err != nil {
		return err
	}
	scope := item.Scope.Normalize()
	_, err = s.db.ExecContext(ctx, `INSERT INTO knowledge_items (id, workspace_id, project_id, source_reference, content_hash, value_json) VALUES (?, ?, ?, ?, ?, ?)`, item.ID, scope.WorkspaceID, scope.ProjectID, item.Provenance.Reference, item.Provenance.ContentHash, value)
	return err
}

func (s *Store) GetKnowledge(ctx context.Context, scope coreworkspace.Context, id string) (coreknowledge.Item, error) {
	return findKnowledge(s.db.QueryRowContext(ctx, `SELECT value_json FROM knowledge_items WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, scope.Normalize().WorkspaceID, scope.Normalize().ProjectID))
}

func (s *Store) FindKnowledgeByProvenance(ctx context.Context, scope coreworkspace.Context, reference, hash string) (coreknowledge.Item, error) {
	scope = scope.Normalize()
	return findKnowledge(s.db.QueryRowContext(ctx, `SELECT value_json FROM knowledge_items WHERE workspace_id = ? AND project_id = ? AND source_reference = ? AND content_hash = ?`, scope.WorkspaceID, scope.ProjectID, reference, hash))
}

func (s *Store) ListKnowledge(ctx context.Context, scope coreworkspace.Context, filter ports.KnowledgeFilter) ([]coreknowledge.Item, error) {
	scope = scope.Normalize()
	query, args := `SELECT value_json FROM knowledge_items WHERE workspace_id = ? AND project_id = ?`, []any{scope.WorkspaceID, scope.ProjectID}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []coreknowledge.Item{}
	for rows.Next() {
		var value []byte
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		var item coreknowledge.Item
		if err := json.Unmarshal(value, &item); err != nil {
			return nil, err
		}
		if !matchesFilter(item, filter) {
			continue
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) UpdateKnowledge(ctx context.Context, item coreknowledge.Item, expectedVersion int64) error {
	if err := item.Validate(); err != nil {
		return err
	}
	value, err := json.Marshal(item)
	if err != nil {
		return err
	}
	scope := item.Scope.Normalize()
	result, err := s.db.ExecContext(ctx, `UPDATE knowledge_items SET source_reference = ?, content_hash = ?, value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND json_extract(value_json, '$.version') = ?`, item.Provenance.Reference, item.Provenance.ContentHash, value, item.ID, scope.WorkspaceID, scope.ProjectID, expectedVersion)
	return versionResult(result, err)
}

func (s *Store) RemoveKnowledge(ctx context.Context, scope coreworkspace.Context, id string) error {
	scope = scope.Normalize()
	result, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_items WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, scope.WorkspaceID, scope.ProjectID)
	return notFoundResult(result, err)
}

func (s *Store) CreateSkill(ctx context.Context, skill coreknowledge.Skill) error {
	if err := skill.Validate(); err != nil {
		return err
	}
	value, err := json.Marshal(skill)
	if err != nil {
		return err
	}
	scope := skill.Scope.Normalize()
	_, err = s.db.ExecContext(ctx, `INSERT INTO knowledge_skills (id, workspace_id, project_id, value_json) VALUES (?, ?, ?, ?)`, skill.ID, scope.WorkspaceID, scope.ProjectID, value)
	return err
}

func (s *Store) GetSkill(ctx context.Context, scope coreworkspace.Context, id string) (coreknowledge.Skill, error) {
	scope = scope.Normalize()
	return findSkill(s.db.QueryRowContext(ctx, `SELECT value_json FROM knowledge_skills WHERE id = ? AND workspace_id = ? AND project_id = ?`, id, scope.WorkspaceID, scope.ProjectID))
}

func (s *Store) ListSkills(ctx context.Context, scope coreworkspace.Context, filter ports.KnowledgeFilter) ([]coreknowledge.Skill, error) {
	scope = scope.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT value_json FROM knowledge_skills WHERE workspace_id = ? AND project_id = ?`, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	skills := []coreknowledge.Skill{}
	for rows.Next() {
		var value []byte
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		var skill coreknowledge.Skill
		if err := json.Unmarshal(value, &skill); err != nil {
			return nil, err
		}
		if matchesSkillFilter(skill, filter) {
			skills = append(skills, skill)
		}
	}
	return skills, rows.Err()
}

func (s *Store) UpdateSkill(ctx context.Context, skill coreknowledge.Skill, expectedVersion int64) error {
	if err := skill.Validate(); err != nil {
		return err
	}
	value, err := json.Marshal(skill)
	if err != nil {
		return err
	}
	scope := skill.Scope.Normalize()
	result, err := s.db.ExecContext(ctx, `UPDATE knowledge_skills SET value_json = ? WHERE id = ? AND workspace_id = ? AND project_id = ? AND json_extract(value_json, '$.version') = ?`, value, skill.ID, scope.WorkspaceID, scope.ProjectID, expectedVersion)
	return versionResult(result, err)
}

func (s *Store) GrantKnowledgeRole(ctx context.Context, membership coreknowledge.Membership) error {
	if err := membership.Validate(); err != nil {
		return err
	}
	scope := membership.Scope.Normalize()
	_, err := s.db.ExecContext(ctx, `INSERT INTO knowledge_memberships (workspace_id, project_id, principal, role) VALUES (?, ?, ?, ?) ON CONFLICT(workspace_id, project_id, principal) DO UPDATE SET role = excluded.role`, scope.WorkspaceID, scope.ProjectID, membership.Principal, membership.Role)
	return err
}

func (s *Store) RevokeKnowledgeRole(ctx context.Context, scope coreworkspace.Context, principal string) error {
	scope = scope.Normalize()
	result, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_memberships WHERE workspace_id = ? AND project_id = ? AND principal = ?`, scope.WorkspaceID, scope.ProjectID, strings.TrimSpace(principal))
	return notFoundResult(result, err)
}

func (s *Store) ListKnowledgeRoles(ctx context.Context, scope coreworkspace.Context) ([]coreknowledge.Membership, error) {
	scope = scope.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT principal, role FROM knowledge_memberships WHERE workspace_id = ? AND project_id = ? ORDER BY principal`, scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []coreknowledge.Membership{}
	for rows.Next() {
		var value coreknowledge.Membership
		value.Scope = scope
		if err := rows.Scan(&value.Principal, &value.Role); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) SaveKnowledgeVector(ctx context.Context, vector ports.KnowledgeVector) error {
	if strings.TrimSpace(vector.ID) == "" || len(vector.Values) == 0 || strings.TrimSpace(vector.ContentHash) == "" {
		return fmt.Errorf("knowledge vector id, content hash, and values are required")
	}
	values, err := json.Marshal(vector.Values)
	if err != nil {
		return err
	}
	scope := vector.Scope.Normalize()
	_, err = s.db.ExecContext(ctx, `INSERT INTO knowledge_vectors (id, is_skill, workspace_id, project_id, content_hash, model, values_json) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id, is_skill, workspace_id, project_id) DO UPDATE SET content_hash = excluded.content_hash, model = excluded.model, values_json = excluded.values_json`, vector.ID, boolValue(vector.IsSkill), scope.WorkspaceID, scope.ProjectID, vector.ContentHash, vector.Model, values)
	return err
}

func (s *Store) RemoveKnowledgeVector(ctx context.Context, scope coreworkspace.Context, id string, isSkill bool) error {
	scope = scope.Normalize()
	_, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_vectors WHERE id = ? AND is_skill = ? AND workspace_id = ? AND project_id = ?`, id, boolValue(isSkill), scope.WorkspaceID, scope.ProjectID)
	return err
}

func (s *Store) ListKnowledgeVectors(ctx context.Context, scope coreworkspace.Context, isSkill bool) ([]ports.KnowledgeVector, error) {
	scope = scope.Normalize()
	rows, err := s.db.QueryContext(ctx, `SELECT id, content_hash, model, values_json FROM knowledge_vectors WHERE workspace_id = ? AND project_id = ? AND is_skill = ?`, scope.WorkspaceID, scope.ProjectID, boolValue(isSkill))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ports.KnowledgeVector{}
	for rows.Next() {
		value := ports.KnowledgeVector{Scope: scope, IsSkill: isSkill}
		var raw []byte
		if err := rows.Scan(&value.ID, &value.ContentHash, &value.Model, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &value.Values); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func findKnowledge(row *sql.Row) (coreknowledge.Item, error) {
	var value []byte
	if err := row.Scan(&value); errors.Is(err, sql.ErrNoRows) {
		return coreknowledge.Item{}, coreknowledge.ErrNotFound
	} else if err != nil {
		return coreknowledge.Item{}, err
	}
	var item coreknowledge.Item
	if err := json.Unmarshal(value, &item); err != nil {
		return coreknowledge.Item{}, err
	}
	return item, nil
}

func findSkill(row *sql.Row) (coreknowledge.Skill, error) {
	var value []byte
	if err := row.Scan(&value); errors.Is(err, sql.ErrNoRows) {
		return coreknowledge.Skill{}, coreknowledge.ErrNotFound
	} else if err != nil {
		return coreknowledge.Skill{}, err
	}
	var skill coreknowledge.Skill
	if err := json.Unmarshal(value, &skill); err != nil {
		return coreknowledge.Skill{}, err
	}
	return skill, nil
}

func versionResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return coreknowledge.ErrVersionConflict
	}
	return nil
}

func notFoundResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return coreknowledge.ErrNotFound
	}
	return nil
}

func matchesFilter(item coreknowledge.Item, filter ports.KnowledgeFilter) bool {
	return scopeMatch(item.SessionID, filter.SessionID) && scopeMatch(item.TaskID, filter.TaskID) && (len(filter.Kinds) == 0 || hasKind(filter.Kinds, item.Kind))
}

func matchesSkillFilter(skill coreknowledge.Skill, filter ports.KnowledgeFilter) bool {
	return scopeMatch(skill.SessionID, filter.SessionID) && scopeMatch(skill.TaskID, filter.TaskID)
}

func scopeMatch(value, filter string) bool { return filter == "" || value == "" || value == filter }

func hasKind(values []coreknowledge.ItemKind, target coreknowledge.ItemKind) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

const schema = `
PRAGMA busy_timeout = 5000;
PRAGMA journal_mode = WAL;
CREATE TABLE IF NOT EXISTS knowledge_items (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', source_reference TEXT NOT NULL, content_hash TEXT NOT NULL, value_json TEXT NOT NULL,
 UNIQUE(workspace_id, project_id, source_reference, content_hash)
);
CREATE INDEX IF NOT EXISTS idx_knowledge_items_scope ON knowledge_items(workspace_id, project_id, id);
CREATE TABLE IF NOT EXISTS knowledge_skills (
 id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', value_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_knowledge_skills_scope ON knowledge_skills(workspace_id, project_id, id);
CREATE TABLE IF NOT EXISTS knowledge_memberships (
 workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', principal TEXT NOT NULL, role TEXT NOT NULL,
 PRIMARY KEY(workspace_id, project_id, principal)
);
CREATE TABLE IF NOT EXISTS knowledge_vectors (
 id TEXT NOT NULL, is_skill TEXT NOT NULL, workspace_id TEXT NOT NULL, project_id TEXT NOT NULL DEFAULT '', content_hash TEXT NOT NULL, model TEXT NOT NULL DEFAULT '', values_json BLOB NOT NULL,
 PRIMARY KEY(id, is_skill, workspace_id, project_id)
);
CREATE INDEX IF NOT EXISTS idx_knowledge_vectors_scope ON knowledge_vectors(workspace_id, project_id, is_skill);
CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(
 id UNINDEXED, is_skill UNINDEXED, workspace_id UNINDEXED, project_id UNINDEXED, session_id UNINDEXED, task_id UNINDEXED, trust UNINDEXED, kind UNINDEXED, body
);`
