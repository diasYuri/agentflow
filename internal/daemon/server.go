package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/thejerf/suture/v4"

	channelapp "github.com/diasYuri/agentflow/internal/app/channel"
	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Server struct {
	cfg            Config
	manager        *Manager
	health         *coreports.MultiProviderHealth
	startedAt      time.Time
	stop           context.CancelFunc
	logger         *slog.Logger
	scopeResolver  workspaceContextResolver
	knowledge      *appknowledge.Service
	knowledgeActor coremaestro.Actor
	reviewerActor  coremaestro.Actor
	channelGateway *channelapp.Gateway
}

type workspaceContextResolver interface {
	ResolveContext(context.Context, string, string) (coreworkspace.Context, error)
}

func NewServer(cfg Config, manager *Manager, startedAt time.Time, stop context.CancelFunc, logger *slog.Logger, health ...*coreports.MultiProviderHealth) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	var resolvedHealth *coreports.MultiProviderHealth
	if len(health) > 0 {
		resolvedHealth = health[0]
	}
	return &Server{cfg: cfg, manager: manager, health: resolvedHealth, startedAt: startedAt, stop: stop, logger: logger}
}

func (s *Server) SetWorkflowDefinitionScopeResolver(resolver workspaceContextResolver) {
	s.scopeResolver = resolver
}

func (s *Server) SetKnowledgeService(service *appknowledge.Service, actor coremaestro.Actor) {
	s.knowledge, s.knowledgeActor = service, actor
	s.reviewerActor = coremaestro.Actor{ID: actor.ID, Kind: coremaestro.ActorService, DisplayName: "agentflow-reviewer"}
}

func (s *Server) SetChannelGateway(gateway *channelapp.Gateway) { s.channelGateway = gateway }

func (s *Server) Serve(ctx context.Context) error {
	if err := os.MkdirAll(parentDir(s.cfg.SocketPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(s.cfg.SocketPath)
	listener, err := net.Listen("unix", s.cfg.SocketPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(s.cfg.SocketPath)
	}()
	if err := os.Chmod(s.cfg.SocketPath, 0o600); err != nil {
		return err
	}
	server := &http.Server{Handler: s.routes()}
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(listener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		err := <-done
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return suture.ErrDoNotRestart
	case err := <-done:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return suture.ErrDoNotRestart
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/daemon/status", s.handleDaemonStatus)
	mux.HandleFunc("/v1/daemon/stop", s.handleDaemonStop)
	mux.HandleFunc("/v1/workflow-definitions", s.handleWorkflowDefinitions)
	mux.HandleFunc("/v1/workflow-definitions/", s.handleWorkflowDefinition)
	mux.HandleFunc("/v1/workflows", s.handleWorkflows)
	mux.HandleFunc("/v1/workflows/", s.handleWorkflow)
	mux.HandleFunc("/v1/providers/health", s.handleProviderHealth)
	mux.HandleFunc("/v1/heal-jobs", s.handleHealJobs)
	mux.HandleFunc("/v1/knowledge/", s.handleKnowledge)
	mux.HandleFunc("/v2/channel/mappings", s.handleChannelMappings)
	mux.HandleFunc("/v2/channel/mappings/", s.handleChannelMapping)
	mux.HandleFunc("/v2/objectives", s.handleV2Objectives)
	mux.HandleFunc("/v2/objectives/", s.handleV2Objective)
	mux.HandleFunc("/v2/plans/", s.handleV2Plan)
	registerDebugRoutes(mux)
	return mux
}

func (s *Server) handleDaemonStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, DaemonStatus{
		Running:   true,
		PID:       os.Getpid(),
		StartedAt: s.startedAt,
		Socket:    s.cfg.SocketPath,
		Runs:      len(s.manager.ListWorkflows()),
	})
}

func (s *Server) handleDaemonStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	defer s.stop()
	writeJSON(w, http.StatusOK, StopResponse{Stopping: true})
}

func (s *Server) handleProviderHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp := ProviderHealthResponse{Providers: []ProviderHealthEntry{}}
	if breaker := s.manager.CircuitBreaker(); breaker != nil {
		for _, st := range breaker.AllStatus() {
			resp.Providers = append(resp.Providers, ProviderHealthEntry{
				Name:        st.Name,
				Available:   st.Available,
				Reason:      st.Reason,
				CircuitOpen: st.CircuitOpen,
			})
		}
	} else if s.health != nil {
		for _, st := range s.health.All() {
			resp.Providers = append(resp.Providers, ProviderHealthEntry{
				Name:      st.Name,
				Available: st.Available,
				Reason:    st.Reason,
			})
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWorkflows(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, ListWorkflowsResponse{Runs: s.manager.ListWorkflows()})
	case http.MethodPost:
		var req RunWorkflowRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		run, err := s.manager.StartWorkflow(req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, RunWorkflowResponse{Run: run})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleHealJobs is the entry point for the self-heal
// queue. POST enrolls a heal job (writes the on-disk
// marker and adds it to the in-memory map). GET returns
// the current list. The HealSupervisor consumes the
// queue when supervised runs reach a terminal state.
func (s *Server) handleHealJobs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, ListHealJobsResponse{HealJobs: s.manager.ListHealJobs()})
	case http.MethodPost:
		var job HealJob
		if err := json.NewDecoder(r.Body).Decode(&job); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		persisted, err := s.manager.RegisterHealJob(job)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, RegisterHealJobResponse{HealJob: persisted})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleWorkflowDefinitions(w http.ResponseWriter, r *http.Request) {
	scope, err := s.workflowDefinitionScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch r.Method {
	case http.MethodGet:
		definitions, err := s.manager.ListWorkflowDefinitionsInWorkspace(r.Context(), scope)
		if err != nil {
			writeError(w, statusForWorkflowDefinitionError(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, WorkflowDefinitionsResponse{Definitions: definitions})
	case http.MethodPost:
		spec, err := decodeWorkflowSpecRequest(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		definition, err := s.manager.CreateWorkflowDefinitionInWorkspace(r.Context(), scope, spec)
		if err != nil {
			writeError(w, statusForWorkflowDefinitionError(err), err.Error())
			return
		}
		w.Header().Set("Location", workflowDefinitionLocation(scope, definition.ID))
		writeJSON(w, http.StatusCreated, WorkflowDefinitionResponse{WorkflowDefinition: definition})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func workflowDefinitionLocation(scope coreworkspace.Context, id string) string {
	scope = scope.Normalize()
	query := url.Values{"workspace_id": {string(scope.WorkspaceID)}}
	if scope.ProjectID != "" {
		query.Set("project_id", string(scope.ProjectID))
	}
	return "/v1/workflow-definitions/" + url.PathEscape(id) + "?" + query.Encode()
}

func (s *Server) handleWorkflowDefinition(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/workflow-definitions/"))
	id = strings.Trim(id, "/")
	if id == "" {
		writeError(w, http.StatusNotFound, "workflow definition not found")
		return
	}
	scope, err := s.workflowDefinitionScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch r.Method {
	case http.MethodGet:
		definition, err := s.manager.GetWorkflowDefinitionInWorkspace(r.Context(), scope, id)
		if err != nil {
			writeError(w, statusForWorkflowDefinitionError(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, WorkflowDefinitionResponse{WorkflowDefinition: definition})
	case http.MethodPut:
		spec, err := decodeWorkflowSpecRequest(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		definition, err := s.manager.UpdateWorkflowDefinitionInWorkspace(r.Context(), scope, id, spec)
		if err != nil {
			writeError(w, statusForWorkflowDefinitionError(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, WorkflowDefinitionResponse{WorkflowDefinition: definition})
	case http.MethodDelete:
		if err := s.manager.DeleteWorkflowDefinitionInWorkspace(r.Context(), scope, id); err != nil {
			writeError(w, statusForWorkflowDefinitionError(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) workflowDefinitionScope(r *http.Request) (coreworkspace.Context, error) {
	scope := coreworkspace.Context{
		WorkspaceID: coreworkspace.WorkspaceID(r.URL.Query().Get("workspace_id")),
		ProjectID:   coreworkspace.ProjectID(r.URL.Query().Get("project_id")),
	}.Normalize()
	if s.scopeResolver != nil {
		resolved, err := s.scopeResolver.ResolveContext(r.Context(), string(scope.WorkspaceID), string(scope.ProjectID))
		if err != nil {
			return coreworkspace.Context{}, fmt.Errorf("resolve workspace context: %w", err)
		}
		return resolved, nil
	}
	if err := scope.Validate(); err != nil {
		return coreworkspace.Context{}, fmt.Errorf("invalid workspace context: %w", err)
	}
	return scope, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func decodeWorkflowSpecRequest(r *http.Request) (coreworkflow.WorkflowSpec, error) {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var spec coreworkflow.WorkflowSpec
	if err := decoder.Decode(&spec); err != nil {
		return coreworkflow.WorkflowSpec{}, err
	}
	return spec, nil
}

func statusForWorkflowDefinitionError(err error) int {
	if errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	if errors.Is(err, ErrWorkflowDefinitionConflict) {
		return http.StatusConflict
	}
	if errors.Is(err, ErrWorkflowDefinitionInvalid) {
		return http.StatusBadRequest
	}
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not configured") {
			return http.StatusServiceUnavailable
		}
	}
	return http.StatusInternalServerError
}

func statusForError(err error) int {
	if errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "only paused runs can be resumed") ||
			strings.Contains(msg, "only wait_approval runs can be approved") ||
			strings.Contains(msg, "only wait_approval runs can be rejected") ||
			strings.Contains(msg, "is not active in this daemon process") ||
			strings.Contains(msg, "has no persisted request") ||
			strings.Contains(msg, "is already success") ||
			strings.Contains(msg, "is already failed") ||
			strings.Contains(msg, "is already cancelled") {
			return http.StatusConflict
		}
	}
	return http.StatusInternalServerError
}

func parentDir(path string) string {
	if i := strings.LastIndex(path, string(os.PathSeparator)); i >= 0 {
		return path[:i]
	}
	return "."
}

func (s *Server) String() string {
	return fmt.Sprintf("agentflowd-rpc(%s)", s.cfg.SocketPath)
}
