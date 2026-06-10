package daemon

import (
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) handleWorkflow(w http.ResponseWriter, r *http.Request) {
	route, ok := parseWorkflowRoute(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "workflow run not found")
		return
	}

	if s.handleWorkflowStatus(w, r, route) {
		return
	}
	if s.handleWorkflowLogs(w, r, route) {
		return
	}
	if s.handleWorkflowEvents(w, r, route) {
		return
	}
	if s.handleWorkflowAction(w, r, route) {
		return
	}
	if s.handleWorkflowArtifacts(w, r, route) {
		return
	}
	if s.handleWorkflowArtifactPath(w, r, route) {
		return
	}
	if s.handleWorkflowArtifact(w, r, route) {
		return
	}
	if s.handleWorkflowNodes(w, r, route) {
		return
	}
	if s.handleWorkflowNode(w, r, route) {
		return
	}
	if s.handleWorkflowPlan(w, r, route) {
		return
	}
	if s.handleWorkflowSummary(w, r, route) {
		return
	}
	if s.handleWorkflowTimeline(w, r, route) {
		return
	}
	if s.handleWorkflowInspect(w, r, route) {
		return
	}
	writeError(w, http.StatusNotFound, "endpoint not found")
}

func (s *Server) handleWorkflowStatus(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if len(route.parts) != 1 || r.Method != http.MethodGet {
		return false
	}
	run, ok := s.manager.WorkflowStatus(route.runID)
	if !ok {
		writeError(w, http.StatusNotFound, "workflow run not found")
		return true
	}
	writeJSON(w, http.StatusOK, RunWorkflowResponse{Run: run})
	return true
}

func (s *Server) handleWorkflowLogs(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("logs") || r.Method != http.MethodGet {
		return false
	}
	lines, err := s.manager.WorkflowLogs(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, LogsResponse{RunID: route.runID, Lines: lines})
	return true
}

func (s *Server) handleWorkflowEvents(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("events") || r.Method != http.MethodGet {
		return false
	}
	cursor, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = defaultEventLimit
	}
	if limit > maxEventLimit {
		limit = maxEventLimit
	}
	if cursor < 0 {
		cursor = 0
	}
	resp, err := s.manager.WorkflowEvents(route.runID, cursor, limit)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowAction(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if r.Method != http.MethodPost {
		return false
	}

	switch {
	case route.matchesExact("cancel"):
		run, err := s.manager.CancelWorkflow(route.runID)
		if err != nil {
			writeError(w, statusForError(err), err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, CancelWorkflowResponse{Run: run})
		return true
	case route.matchesExact("pause"):
		run, err := s.manager.PauseWorkflow(route.runID)
		if err != nil {
			writeError(w, statusForError(err), err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, PauseWorkflowResponse{Run: run})
		return true
	case route.matchesExact("resume"):
		run, err := s.manager.ResumeWorkflow(route.runID)
		if err != nil {
			writeError(w, statusForError(err), err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, ResumeWorkflowResponse{Run: run})
		return true
	case route.matchesExact("approve"):
		run, err := s.manager.ApproveWorkflow(route.runID)
		if err != nil {
			writeError(w, statusForError(err), err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, ApproveWorkflowResponse{Run: run})
		return true
	case route.matchesExact("reject"):
		reason := strings.TrimSpace(r.URL.Query().Get("reason"))
		run, err := s.manager.RejectWorkflow(route.runID, reason)
		if err != nil {
			writeError(w, statusForError(err), err.Error())
			return true
		}
		writeJSON(w, http.StatusOK, RejectWorkflowResponse{Run: run})
		return true
	default:
		return false
	}
}

func (s *Server) handleWorkflowArtifacts(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("artifacts") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowArtifacts(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowArtifactPath(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("artifact-path") || r.Method != http.MethodGet {
		return false
	}
	artifactID := r.URL.Query().Get("artifact_id")
	if artifactID == "" {
		writeError(w, http.StatusBadRequest, "artifact_id is required")
		return true
	}
	path, err := s.manager.WorkflowArtifactPath(route.runID, artifactID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, map[string]string{"run_id": route.runID, "artifact_id": artifactID, "path": path})
	return true
}

func (s *Server) handleWorkflowArtifact(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesNested("artifacts") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowArtifact(route.runID, route.tail)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowNodes(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("nodes") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowNodes(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowNode(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesNested("nodes") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowNode(route.runID, route.tail)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowPlan(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("plan") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowPlan(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowSummary(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("summary") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowSummary(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowTimeline(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("timeline") || r.Method != http.MethodGet {
		return false
	}
	cursor, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	resp, err := s.manager.WorkflowTimeline(route.runID, cursor, limit)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

func (s *Server) handleWorkflowInspect(w http.ResponseWriter, r *http.Request, route workflowRoute) bool {
	if !route.matchesExact("inspect") || r.Method != http.MethodGet {
		return false
	}
	resp, err := s.manager.WorkflowInspect(route.runID)
	if err != nil {
		writeError(w, statusForError(err), err.Error())
		return true
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}
