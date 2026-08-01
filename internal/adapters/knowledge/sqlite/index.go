package sqlite

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func (s *Store) IndexKnowledge(ctx context.Context, item coreknowledge.Item) error {
	return s.index(ctx, item.ID, false, item.Scope, item.SessionID, item.TaskID, item.Trust, item.Kind, item.Title+"\n"+item.Content)
}

func (s *Store) RemoveKnowledgeIndex(ctx context.Context, scope coreworkspace.Context, id string) error {
	return s.removeIndex(ctx, scope, id, false)
}

func (s *Store) IndexSkill(ctx context.Context, skill coreknowledge.Skill) error {
	return s.index(ctx, skill.ID, true, skill.Scope, skill.SessionID, skill.TaskID, skill.Trust, coreknowledge.ItemDocument, skill.Name+"\n"+skill.Instructions)
}

func (s *Store) RemoveSkillIndex(ctx context.Context, scope coreworkspace.Context, id string) error {
	return s.removeIndex(ctx, scope, id, true)
}

func (s *Store) index(ctx context.Context, id string, isSkill bool, scope coreworkspace.Context, sessionID, taskID string, trust coreknowledge.Trust, kind coreknowledge.ItemKind, body string) error {
	scope = scope.Normalize()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE id = ? AND is_skill = ? AND workspace_id = ? AND project_id = ?`, id, boolValue(isSkill), scope.WorkspaceID, scope.ProjectID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_fts (id, is_skill, workspace_id, project_id, session_id, task_id, trust, kind, body) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, boolValue(isSkill), scope.WorkspaceID, scope.ProjectID, sessionID, taskID, trust, kind, body); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) removeIndex(ctx context.Context, scope coreworkspace.Context, id string, isSkill bool) error {
	scope = scope.Normalize()
	_, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE id = ? AND is_skill = ? AND workspace_id = ? AND project_id = ?`, id, boolValue(isSkill), scope.WorkspaceID, scope.ProjectID)
	return err
}

func (s *Store) RebuildKnowledgeIndex(ctx context.Context, scope coreworkspace.Context) error {
	scope = scope.Normalize()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE workspace_id = ? AND project_id = ?`, scope.WorkspaceID, scope.ProjectID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	items, err := s.ListKnowledge(ctx, scope, ports.KnowledgeFilter{})
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := s.IndexKnowledge(ctx, item); err != nil {
			return err
		}
	}
	skills, err := s.ListSkills(ctx, scope, ports.KnowledgeFilter{})
	if err != nil {
		return err
	}
	for _, skill := range skills {
		if skill.Status == coreknowledge.SkillApproved {
			if err := s.IndexSkill(ctx, skill); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) SearchKnowledgeIndex(ctx context.Context, input ports.KnowledgeIndexQuery) ([]ports.KnowledgeMatch, error) {
	scope := input.Scope.Normalize()
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	where, args := []string{"workspace_id = ?", "project_id = ?"}, []any{scope.WorkspaceID, scope.ProjectID}
	if len(input.Trust) > 0 {
		where = append(where, "trust IN ("+placeholders(len(input.Trust))+")")
		for _, trust := range input.Trust {
			args = append(args, trust)
		}
	}
	if input.SessionID != "" {
		where, args = append(where, "(session_id = '' OR session_id = ?)"), append(args, input.SessionID)
	}
	if input.TaskID != "" {
		where, args = append(where, "(task_id = '' OR task_id = ?)"), append(args, input.TaskID)
	}
	if len(input.Kinds) > 0 {
		where = append(where, "kind IN ("+placeholders(len(input.Kinds))+")")
		for _, kind := range input.Kinds {
			args = append(args, kind)
		}
	}
	if !input.IncludeSkill {
		where = append(where, "is_skill = '0'")
	}
	query := strings.TrimSpace(input.Query)
	if query != "" {
		terms := lexicalTerms(query)
		if terms == "" {
			return []ports.KnowledgeMatch{}, nil
		}
		where, args = append(where, "knowledge_fts MATCH ?"), append(args, terms)
	}
	statement := `SELECT id, is_skill, `
	if query == "" {
		statement += `1.0`
	} else {
		statement += `-bm25(knowledge_fts)`
	}
	statement += ` AS score FROM knowledge_fts WHERE ` + strings.Join(where, " AND ")
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := []ports.KnowledgeMatch{}
	for rows.Next() {
		var match ports.KnowledgeMatch
		var isSkill string
		if err := rows.Scan(&match.ID, &isSkill, &match.Score); err != nil {
			return nil, err
		}
		match.IsSkill, match.Reason = isSkill == "1", lexicalReason(query)
		matches = append(matches, match)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].ID < matches[j].ID
	})
	return matches, nil
}

func placeholders(count int) string { return strings.TrimSuffix(strings.Repeat("?,", count), ",") }

func boolValue(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func lexicalTerms(value string) string {
	words := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len(words) == 0 {
		return ""
	}
	return strings.Join(words, " OR ")
}

func lexicalReason(query string) string {
	if strings.TrimSpace(query) == "" {
		return "scoped knowledge"
	}
	return fmt.Sprintf("lexical match for %q", strings.TrimSpace(query))
}
