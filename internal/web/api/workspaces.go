package api

import (
	"net/http"
	"strings"
)

type WorkspaceResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Service) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	if s.Workspaces == nil {
		writeError(w, http.StatusNotImplemented, "workspace service is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		values, err := s.Workspaces.List(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]WorkspaceResponse, 0, len(values))
		for _, value := range values {
			out = append(out, WorkspaceResponse{ID: string(value.ID), Name: value.Name})
		}
		writeJSON(w, http.StatusOK, map[string]any{"workspaces": out})
	case http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		value, err := s.Workspaces.Add(r.Context(), req.Name)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "already exists") {
				status = http.StatusConflict
			}
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, WorkspaceResponse{ID: string(value.ID), Name: value.Name})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) handleWorkspaceChild(w http.ResponseWriter, r *http.Request) {
	selector, sub := trimPrefixPath(r.URL.Path, "/api/v1/workspaces/")
	if selector == "" || s.Workspaces == nil {
		http.NotFound(w, r)
		return
	}
	if sub == "" {
		switch r.Method {
		case http.MethodGet:
			value, err := s.Workspaces.Resolve(r.Context(), selector)
			if err != nil {
				writeError(w, http.StatusNotFound, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, WorkspaceResponse{ID: string(value.ID), Name: value.Name})
		case http.MethodDelete:
			if err := s.Workspaces.Remove(r.Context(), selector); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}
	sub = strings.Trim(sub, "/")
	if sub == "projects" {
		s.handleWorkspaceProjects(w, r, selector)
		return
	}
	if !strings.HasPrefix(sub, "projects/") {
		http.NotFound(w, r)
		return
	}
	projectSelector, projectSub := trimPrefixPath(sub, "projects/")
	project, err := s.Workspaces.ResolveProject(r.Context(), selector, projectSelector)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	switch {
	case projectSub == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, ProjectResponse{
			ID:          string(project.ID),
			WorkspaceID: string(project.WorkspaceID),
			Name:        project.Name,
			Path:        project.Path,
		})
	case strings.Trim(projectSub, "/") == "sessions" && r.Method == http.MethodGet:
		sessions, err := s.Sessions.ListInWorkspace(r.Context(), string(project.WorkspaceID), project.Name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	case strings.Trim(projectSub, "/") == "sessions" && r.Method == http.MethodPost:
		s.handleCreateSessionInWorkspace(w, r, string(project.WorkspaceID), project.Name)
	default:
		http.NotFound(w, r)
	}
}

func (s *Service) handleWorkspaceProjects(w http.ResponseWriter, r *http.Request, selector string) {
	switch r.Method {
	case http.MethodGet:
		projects, err := s.Workspaces.ListProjects(r.Context(), selector)
		if err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		out := make([]ProjectResponse, 0, len(projects))
		for _, project := range projects {
			out = append(out, ProjectResponse{
				ID:          string(project.ID),
				WorkspaceID: string(project.WorkspaceID),
				Name:        project.Name,
				Path:        project.Path,
			})
		}
		writeJSON(w, http.StatusOK, projectsListResponse{Projects: out})
	case http.MethodPost:
		var req createProjectRequest
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		project, err := s.Workspaces.AddProject(r.Context(), selector, req.Name, req.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, ProjectResponse{
			ID:          string(project.ID),
			WorkspaceID: string(project.WorkspaceID),
			Name:        project.Name,
			Path:        project.Path,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
