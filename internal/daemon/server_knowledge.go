package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type knowledgeIngestRequest struct {
	Kind            coreknowledge.ItemKind       `json:"kind"`
	Title           string                       `json:"title"`
	Content         string                       `json:"content"`
	Classification  coreknowledge.Classification `json:"classification"`
	Source          coreknowledge.SourceKind     `json:"source"`
	SourceReference string                       `json:"source_reference"`
	SessionID       string                       `json:"session_id"`
	TaskID          string                       `json:"task_id"`
}

type knowledgeSkillRequest struct {
	Name            string                       `json:"name"`
	Instructions    string                       `json:"instructions"`
	Permissions     []string                     `json:"permissions"`
	Classification  coreknowledge.Classification `json:"classification"`
	Source          coreknowledge.SourceKind     `json:"source"`
	SourceReference string                       `json:"source_reference"`
	Evidence        []coreknowledge.TestEvidence `json:"evidence"`
}

func (s *Server) handleKnowledge(w http.ResponseWriter, r *http.Request) {
	if s.knowledge == nil {
		writeError(w, http.StatusServiceUnavailable, "knowledge service is not configured")
		return
	}
	scope, err := s.workflowDefinitionScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/knowledge/")
	switch {
	case path == "items":
		err = s.handleKnowledgeItems(w, r, scope)
	case strings.HasPrefix(path, "items/"):
		err = s.handleKnowledgeItem(w, r, scope, strings.TrimPrefix(path, "items/"))
	case path == "search":
		err = s.handleKnowledgeSearch(w, r, scope)
	case path == "reindex":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		err = s.knowledge.RebuildIndex(r.Context(), scope)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	case path == "skills":
		err = s.handleKnowledgeSkills(w, r, scope)
	case strings.HasPrefix(path, "skills/"):
		err = s.handleKnowledgeSkill(w, r, scope, strings.TrimPrefix(path, "skills/"))
	case path == "members":
		err = s.handleKnowledgeMembers(w, r, scope)
	default:
		writeError(w, http.StatusNotFound, "knowledge route not found")
		return
	}
	if err != nil {
		writeError(w, knowledgeStatus(err), err.Error())
	}
}

func (s *Server) handleKnowledgeItems(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context) error {
	switch r.Method {
	case http.MethodGet:
		items, err := s.knowledge.List(r.Context(), appknowledge.ListInput{Scope: scope, Actor: s.knowledgeActor, Filter: ports.KnowledgeFilter{SessionID: r.URL.Query().Get("session_id"), TaskID: r.URL.Query().Get("task_id")}})
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return nil
	case http.MethodPost:
		var input knowledgeIngestRequest
		if err := decodeJSON(r, &input); err != nil {
			return err
		}
		result, err := s.knowledge.Ingest(r.Context(), appknowledge.IngestInput{Scope: scope, SessionID: input.SessionID, TaskID: input.TaskID, Kind: input.Kind, Title: input.Title, Content: input.Content, Classification: input.Classification, Owner: s.knowledgeActor, Source: input.Source, SourceReference: input.SourceReference})
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusCreated, result)
		return nil
	default:
		return methodNotAllowed{}
	}
}

func (s *Server) handleKnowledgeItem(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context, id string) error {
	if r.Method != http.MethodDelete {
		return methodNotAllowed{}
	}
	item, err := s.knowledge.Remove(r.Context(), scope, id, s.knowledgeActor)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, item)
	return nil
}

func (s *Server) handleKnowledgeSearch(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context) error {
	if r.Method != http.MethodGet {
		return methodNotAllowed{}
	}
	selections, err := s.knowledge.Search(r.Context(), appknowledge.SearchInput{Scope: scope, Actor: s.knowledgeActor, SessionID: r.URL.Query().Get("session_id"), TaskID: r.URL.Query().Get("task_id"), Query: r.URL.Query().Get("q"), Limit: parseLimit(r.URL.Query().Get("limit")), IncludeUntrusted: true, IncludeSkills: true})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": selections})
	return nil
}

func (s *Server) handleKnowledgeSkills(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context) error {
	switch r.Method {
	case http.MethodGet:
		values, err := s.knowledge.ListSkills(r.Context(), appknowledge.ListInput{Scope: scope, Actor: s.knowledgeActor})
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"skills": values})
		return nil
	case http.MethodPost:
		var input knowledgeSkillRequest
		if err := decodeJSON(r, &input); err != nil {
			return err
		}
		value, err := s.knowledge.CreateSkill(r.Context(), appknowledge.CreateSkillInput{Scope: scope, Name: input.Name, Instructions: input.Instructions, Permissions: input.Permissions, Classification: input.Classification, Author: s.knowledgeActor, Evidence: input.Evidence, Source: input.Source, SourceReference: input.SourceReference})
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusCreated, value)
		return nil
	default:
		return methodNotAllowed{}
	}
}

func (s *Server) handleKnowledgeSkill(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context, suffix string) error {
	parts := strings.Split(strings.Trim(suffix, "/"), "/")
	if len(parts) != 2 || r.Method != http.MethodPost {
		return methodNotAllowed{}
	}
	var value coreknowledge.Skill
	var err error
	switch parts[1] {
	case "promote":
		value, err = s.knowledge.PromoteSkill(r.Context(), appknowledge.PromoteSkillInput{Scope: scope, SkillID: parts[0], Reviewer: s.reviewerActor})
	case "revoke":
		value, err = s.knowledge.RevokeSkill(r.Context(), appknowledge.RevokeSkillInput{Scope: scope, SkillID: parts[0], Actor: s.knowledgeActor})
	case "archive":
		value, err = s.knowledge.ArchiveSkill(r.Context(), appknowledge.ArchiveSkillInput{Scope: scope, SkillID: parts[0], Actor: s.knowledgeActor})
	default:
		return notFound{}
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, value)
	return nil
}

func (s *Server) handleKnowledgeMembers(w http.ResponseWriter, r *http.Request, scope coreworkspace.Context) error {
	switch r.Method {
	case http.MethodGet:
		values, err := s.knowledge.ListRoles(r.Context(), s.knowledgeActor, scope)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"members": values})
		return nil
	case http.MethodPost:
		var value coreknowledge.Membership
		if err := decodeJSON(r, &value); err != nil {
			return err
		}
		value.Scope = scope
		if err := s.knowledge.GrantRole(r.Context(), s.knowledgeActor, value); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, value)
		return nil
	case http.MethodDelete:
		principal := r.URL.Query().Get("principal")
		if err := s.knowledge.RevokeRole(r.Context(), s.knowledgeActor, scope, principal); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	default:
		return methodNotAllowed{}
	}
}

type methodNotAllowed struct{}

func (methodNotAllowed) Error() string { return "method not allowed" }

type notFound struct{}

func (notFound) Error() string { return "not found" }

func decodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
func parseLimit(value string) int { var limit int; _, _ = fmt.Sscan(value, &limit); return limit }
func knowledgeStatus(err error) int {
	if errors.Is(err, coreknowledge.ErrForbidden) {
		return http.StatusForbidden
	}
	var method methodNotAllowed
	if errors.As(err, &method) {
		return http.StatusMethodNotAllowed
	}
	var missing notFound
	if errors.As(err, &missing) || errors.Is(err, coreknowledge.ErrNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}
