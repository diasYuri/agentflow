package api

import (
	"net/http"
	"strconv"
	"strings"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	"github.com/diasYuri/agentflow/internal/daemon"
)

func (s *Service) localV2Command(r *http.Request) daemon.ChannelCommand {
	return daemon.ChannelCommand{Channel: "local", WorkspaceID: workspaceHeader(r), ProjectID: r.URL.Query().Get("project_id"), ProjectName: r.URL.Query().Get("project_name"), CorrelationID: r.Header.Get("X-AgentFlow-Correlation")}
}

func workspaceHeader(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("X-AgentFlow-Workspace")); value != "" {
		return value
	}
	return "default"
}

func (s *Service) handleV2Objectives(w http.ResponseWriter, r *http.Request) {
	if s.ChannelV2 == nil {
		writeError(w, http.StatusServiceUnavailable, "objectives require agentflowd")
		return
	}
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		values, cursor, err := s.ChannelV2.ListObjectivesV2(r.Context(), s.localV2Command(r), r.URL.Query().Get("cursor"), limit)
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"objectives": values, "next_cursor": cursor})
	case http.MethodPost:
		var input struct {
			Intent string `json:"intent"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		value, err := s.ChannelV2.CreateObjectiveV2(r.Context(), daemon.CreateObjectiveV2Request{ChannelCommand: s.localV2Command(r), Intent: input.Intent})
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, value)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleV2Objective(w http.ResponseWriter, r *http.Request) {
	if s.ChannelV2 == nil {
		writeError(w, http.StatusServiceUnavailable, "objectives require agentflowd")
		return
	}
	id, action := trimPrefixPath(r.URL.Path, "/api/v2/objectives/")
	if id == "" {
		writeError(w, http.StatusNotFound, "objective not found")
		return
	}
	command := s.localV2Command(r)
	if action == "" && r.Method == http.MethodGet {
		value, err := s.ChannelV2.GetObjectiveV2(r.Context(), command, id)
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
		return
	}
	if r.Method != http.MethodPost || !validObjectiveAction(action) {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	value, err := s.ChannelV2.ObjectiveActionV2(r.Context(), command, id, action)
	if err != nil {
		writeV2ChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func validObjectiveAction(value string) bool {
	return value == "approve" || value == "plan" || value == "pause" || value == "cancel"
}

func (s *Service) handleV2Plan(w http.ResponseWriter, r *http.Request) {
	if s.ChannelV2 == nil {
		writeError(w, http.StatusServiceUnavailable, "plans require agentflowd")
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/plans/"), "/")
	value, err := s.ChannelV2.GetPlanV2(r.Context(), s.localV2Command(r), id)
	if err != nil {
		writeV2ChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (s *Service) handleV2Mappings(w http.ResponseWriter, r *http.Request) {
	if s.ChannelV2 == nil {
		writeError(w, http.StatusServiceUnavailable, "channel mappings require agentflowd")
		return
	}
	switch r.Method {
	case http.MethodGet:
		values, err := s.ChannelV2.ListChannelMappingsV2(r.Context(), r.URL.Query().Get("channel"))
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mappings": values})
	case http.MethodPost:
		var value corechannel.IdentityMapping
		if err := decodeJSON(r, &value); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		created, err := s.ChannelV2.CreateChannelMappingV2(r.Context(), value)
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleV2Mapping(w http.ResponseWriter, r *http.Request) {
	if s.ChannelV2 == nil {
		writeError(w, http.StatusServiceUnavailable, "channel mappings require agentflowd")
		return
	}
	if strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/channel/mappings/"), "/") == "resolve" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		value, err := s.ChannelV2.ResolveChannelMappingV2(r.Context(), r.URL.Query().Get("channel"), r.URL.Query().Get("external_workspace_id"), r.URL.Query().Get("external_user_id"))
		if err != nil {
			writeV2ChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
		return
	}
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/channel/mappings/"), "/")
	if err := s.ChannelV2.RevokeChannelMappingV2(r.Context(), id); err != nil {
		writeV2ChannelError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeV2ChannelError(w http.ResponseWriter, err error) {
	status := daemon.HTTPStatus(err)
	if status < http.StatusBadRequest || status >= http.StatusInternalServerError {
		status = http.StatusBadGateway
	}
	writeError(w, status, err.Error())
}
