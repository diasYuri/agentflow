package daemon

import (
	"errors"
	"net/http"
	"strings"

	channelapp "github.com/diasYuri/agentflow/internal/app/channel"
	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
	"github.com/google/uuid"
)

type channelCommandRequest struct {
	Channel             string `json:"channel"`
	ExternalWorkspaceID string `json:"external_workspace_id,omitempty"`
	ExternalUserID      string `json:"external_user_id,omitempty"`
	WorkspaceID         string `json:"workspace_id"`
	ProjectID           string `json:"project_id,omitempty"`
	ProjectName         string `json:"project_name,omitempty"`
	CorrelationID       string `json:"correlation_id,omitempty"`
}

func (r channelCommandRequest) command() channelapp.CommandContext {
	channel := strings.TrimSpace(r.Channel)
	if channel == "" {
		channel = "local"
	}
	correlationID := strings.TrimSpace(r.CorrelationID)
	if correlationID == "" {
		correlationID = uuid.NewString()
	}
	return channelapp.CommandContext{Channel: channel, ExternalWorkspaceID: strings.TrimSpace(r.ExternalWorkspaceID), ExternalUserID: strings.TrimSpace(r.ExternalUserID), Scope: coreworkspace.Context{WorkspaceID: coreworkspace.WorkspaceID(r.WorkspaceID), ProjectID: coreworkspace.ProjectID(r.ProjectID), ProjectName: r.ProjectName}, CorrelationID: correlationID}
}

type createObjectiveRequest struct {
	channelCommandRequest
	Intent string                    `json:"intent"`
	Policy coremaestro.PolicyContext `json:"policy,omitempty"`
}

func (s *Server) handleChannelMappings(w http.ResponseWriter, r *http.Request) {
	if s.channelGateway == nil {
		writeError(w, http.StatusServiceUnavailable, "channel gateway is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		values, err := s.channelGateway.ListMappings(r.Context(), r.URL.Query().Get("channel"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"mappings": values})
	case http.MethodPost:
		var value corechannel.IdentityMapping
		if err := decodeJSON(r, &value); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(value.ID) == "" {
			value.ID = uuid.NewString()
		}
		if err := s.channelGateway.CreateMapping(r.Context(), value); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, value)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleChannelMapping(w http.ResponseWriter, r *http.Request) {
	if s.channelGateway == nil {
		writeError(w, http.StatusServiceUnavailable, "channel gateway is not configured")
		return
	}
	if strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2/channel/mappings/"), "/") == "resolve" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		value, err := s.channelGateway.ResolveMapping(r.Context(), r.URL.Query().Get("channel"), r.URL.Query().Get("external_workspace_id"), r.URL.Query().Get("external_user_id"))
		if err != nil {
			writeChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
		return
	}
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2/channel/mappings/"), "/")
	if err := s.channelGateway.RevokeMapping(r.Context(), id); err != nil {
		writeChannelError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleV2Objectives(w http.ResponseWriter, r *http.Request) {
	if s.channelGateway == nil {
		writeError(w, http.StatusServiceUnavailable, "channel gateway is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		command := channelCommandRequest{Channel: r.URL.Query().Get("channel"), ExternalWorkspaceID: r.URL.Query().Get("external_workspace_id"), ExternalUserID: r.URL.Query().Get("external_user_id"), WorkspaceID: r.URL.Query().Get("workspace_id"), ProjectID: r.URL.Query().Get("project_id"), ProjectName: r.URL.Query().Get("project_name"), CorrelationID: r.URL.Query().Get("correlation_id")}.command()
		values, cursor, err := s.channelGateway.ListObjectives(r.Context(), command, r.URL.Query().Get("cursor"), parseLimit(r.URL.Query().Get("limit")))
		if err != nil {
			writeChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"objectives": values, "next_cursor": cursor})
	case http.MethodPost:
		var input createObjectiveRequest
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		value, err := s.channelGateway.CreateObjective(r.Context(), input.command(), input.Intent, input.Policy)
		if err != nil {
			writeChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, value)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleV2Objective(w http.ResponseWriter, r *http.Request) {
	if s.channelGateway == nil {
		writeError(w, http.StatusServiceUnavailable, "channel gateway is not configured")
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2/objectives/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "objective not found")
		return
	}
	command := channelCommandRequest{Channel: r.URL.Query().Get("channel"), ExternalWorkspaceID: r.URL.Query().Get("external_workspace_id"), ExternalUserID: r.URL.Query().Get("external_user_id"), WorkspaceID: r.URL.Query().Get("workspace_id"), ProjectID: r.URL.Query().Get("project_id"), ProjectName: r.URL.Query().Get("project_name"), CorrelationID: r.URL.Query().Get("correlation_id")}.command()
	if len(parts) == 1 && r.Method == http.MethodGet {
		value, err := s.channelGateway.GetObjective(r.Context(), command, parts[0])
		if err != nil {
			writeChannelError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
		return
	}
	if len(parts) != 2 || r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var value coremaestro.Objective
	var err error
	switch parts[1] {
	case "approve":
		value, err = s.channelGateway.ApproveObjective(r.Context(), command, parts[0])
	case "plan":
		_, err = s.channelGateway.PlanObjective(r.Context(), command, parts[0])
		if err == nil {
			value, err = s.channelGateway.GetObjective(r.Context(), command, parts[0])
		}
	case "pause":
		value, err = s.channelGateway.PauseObjective(r.Context(), command, parts[0])
	case "cancel":
		value, err = s.channelGateway.CancelObjective(r.Context(), command, parts[0])
	default:
		writeError(w, http.StatusNotFound, "objective action not found")
		return
	}
	if err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (s *Server) handleV2Plan(w http.ResponseWriter, r *http.Request) {
	if s.channelGateway == nil {
		writeError(w, http.StatusServiceUnavailable, "channel gateway is not configured")
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2/plans/"), "/")
	command := channelCommandRequest{Channel: r.URL.Query().Get("channel"), ExternalWorkspaceID: r.URL.Query().Get("external_workspace_id"), ExternalUserID: r.URL.Query().Get("external_user_id"), WorkspaceID: r.URL.Query().Get("workspace_id"), ProjectID: r.URL.Query().Get("project_id"), ProjectName: r.URL.Query().Get("project_name"), CorrelationID: r.URL.Query().Get("correlation_id")}.command()
	value, err := s.channelGateway.GetPlan(r.Context(), command, id)
	if err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func writeChannelError(w http.ResponseWriter, err error) {
	if errors.Is(err, channelapp.ErrUnauthorized) {
		writeError(w, http.StatusForbidden, "channel command is not authorized")
		return
	}
	if errors.Is(err, coremaestro.ErrNotFound) {
		writeError(w, http.StatusNotFound, "resource not found")
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}
