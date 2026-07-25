package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Store struct {
	root string
	mu   sync.RWMutex
}

type workspaceRegistry struct {
	Version    int                       `json:"version"`
	Workspaces []coreworkspace.Workspace `json:"workspaces"`
}

func New(root string) *Store {
	return &Store{root: filepath.Clean(root)}
}

func DefaultRoot() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".agentflow")
	}
	return filepath.Join(".", ".agentflow")
}

func (s *Store) ListWorkspaces(context.Context) ([]coreworkspace.Workspace, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	registry, err := s.loadRegistry()
	if err != nil {
		return nil, err
	}
	return append([]coreworkspace.Workspace(nil), registry.Workspaces...), nil
}

func (s *Store) SaveWorkspace(_ context.Context, value coreworkspace.Workspace) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := coreworkspace.NormalizeWorkspace(value)
	if err != nil {
		return err
	}
	registry, err := s.loadRegistry()
	if err != nil {
		return err
	}
	for i := range registry.Workspaces {
		if registry.Workspaces[i].ID == value.ID {
			registry.Workspaces[i] = value
			return s.saveRegistry(registry)
		}
		if strings.EqualFold(registry.Workspaces[i].Name, value.Name) {
			return fmt.Errorf("workspace %q already exists", value.Name)
		}
	}
	registry.Workspaces = append(registry.Workspaces, value)
	return s.saveRegistry(registry)
}

func (s *Store) DeleteWorkspace(_ context.Context, id coreworkspace.WorkspaceID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	registry, err := s.loadRegistry()
	if err != nil {
		return err
	}
	filtered := registry.Workspaces[:0]
	found := false
	for _, value := range registry.Workspaces {
		if value.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, value)
	}
	if !found {
		return fmt.Errorf("workspace %q not found", id)
	}
	registry.Workspaces = filtered
	return s.saveRegistry(registry)
}

func (s *Store) ListProjects(_ context.Context, workspaceID coreworkspace.WorkspaceID) ([]coreworkspace.Project, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err := os.ReadFile(s.projectsPath(workspaceID))
	if err != nil {
		if os.IsNotExist(err) {
			return []coreworkspace.Project{}, nil
		}
		return nil, err
	}
	var projects []coreworkspace.Project
	if err := json.Unmarshal(data, &projects); err != nil {
		return nil, err
	}
	out := make([]coreworkspace.Project, 0, len(projects))
	for _, project := range projects {
		project.WorkspaceID = workspaceID
		if project.ID == "" {
			project.ID = legacyProjectID(workspaceID, project.Name, project.Path)
		}
		normalized, normalizeErr := coreworkspace.NormalizeProject(project)
		if normalizeErr != nil {
			continue
		}
		out = append(out, normalized)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Store) SaveProjects(_ context.Context, workspaceID coreworkspace.WorkspaceID, projects []coreworkspace.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]coreworkspace.Project, 0, len(projects))
	for _, project := range projects {
		project.WorkspaceID = workspaceID
		if project.ID == "" {
			project.ID = legacyProjectID(workspaceID, project.Name, project.Path)
		}
		normalized, err := coreworkspace.NormalizeProject(project)
		if err != nil {
			return err
		}
		out = append(out, normalized)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return writeJSONAtomic(s.projectsPath(workspaceID), out)
}

func (s *Store) loadRegistry() (workspaceRegistry, error) {
	registry := workspaceRegistry{
		Version: 1,
		Workspaces: []coreworkspace.Workspace{{
			ID:   coreworkspace.DefaultWorkspaceID,
			Name: "Default",
		}},
	}
	data, err := os.ReadFile(filepath.Join(s.root, "workspaces.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return registry, nil
		}
		return workspaceRegistry{}, err
	}
	if err := json.Unmarshal(data, &registry); err != nil {
		return workspaceRegistry{}, err
	}
	foundDefault := false
	for _, value := range registry.Workspaces {
		if value.ID == coreworkspace.DefaultWorkspaceID {
			foundDefault = true
			break
		}
	}
	if !foundDefault {
		registry.Workspaces = append(registry.Workspaces, coreworkspace.Workspace{
			ID:   coreworkspace.DefaultWorkspaceID,
			Name: "Default",
		})
	}
	return registry, nil
}

func (s *Store) saveRegistry(registry workspaceRegistry) error {
	registry.Version = 1
	sort.Slice(registry.Workspaces, func(i, j int) bool {
		return registry.Workspaces[i].Name < registry.Workspaces[j].Name
	})
	return writeJSONAtomic(filepath.Join(s.root, "workspaces.json"), registry)
}

func (s *Store) projectsPath(workspaceID coreworkspace.WorkspaceID) string {
	if workspaceID == "" || workspaceID == coreworkspace.DefaultWorkspaceID {
		return filepath.Join(s.root, "projects.json")
	}
	return filepath.Join(s.root, "workspaces", string(workspaceID), "projects.json")
}

func legacyProjectID(workspaceID coreworkspace.WorkspaceID, name, path string) coreworkspace.ProjectID {
	sum := sha256.Sum256([]byte(string(workspaceID) + "\x00" + strings.TrimSpace(name) + "\x00" + filepath.Clean(path)))
	return coreworkspace.ProjectID("legacy-" + hex.EncodeToString(sum[:8]))
}

func writeJSONAtomic(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".agentflow-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o644); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
