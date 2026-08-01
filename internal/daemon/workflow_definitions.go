package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

var ErrWorkflowDefinitionConflict = errors.New("workflow definition conflict")
var ErrWorkflowDefinitionInvalid = errors.New("workflow definition invalid")

type WorkflowDefinitionRecord struct {
	ID          string
	WorkspaceID string
	ProjectID   string
	Name        string
	SpecJSON    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type WorkflowDefinition struct {
	ID          string                         `json:"id"`
	WorkspaceID string                         `json:"workspace_id"`
	ProjectID   string                         `json:"project_id,omitempty"`
	Name        string                         `json:"name"`
	Version     string                         `json:"version"`
	Description string                         `json:"description,omitempty"`
	Inputs      map[string]workflow.InputSpec  `json:"inputs"`
	Outputs     map[string]workflow.OutputSpec `json:"outputs"`
	Graph       string                         `json:"graph"`
	Order       []string                       `json:"order"`
	Spec        workflow.WorkflowSpec          `json:"spec"`
	CreatedAt   time.Time                      `json:"created_at"`
	UpdatedAt   time.Time                      `json:"updated_at"`
}

type WorkflowDefinitionSummary struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	ProjectID   string    `json:"project_id,omitempty"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type WorkflowDefinitionService struct {
	store   *SQLiteRunStore
	rootDir string
}

func NewWorkflowDefinitionService(store *SQLiteRunStore, rootDir string) *WorkflowDefinitionService {
	if rootDir == "" {
		rootDir = defaultWorkflowDefinitionRoot()
	}
	return &WorkflowDefinitionService{store: store, rootDir: rootDir}
}

func (s *WorkflowDefinitionService) Load(ctx context.Context, ref string) (*workflow.WorkflowSpec, string, error) {
	return s.LoadInWorkspace(ctx, coreworkspace.Context{}, ref)
}

func (s *WorkflowDefinitionService) LoadInWorkspace(ctx context.Context, scope coreworkspace.Context, ref string) (*workflow.WorkflowSpec, string, error) {
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return nil, "", err
	}
	record, err := s.lookupRecordInWorkspace(ctx, scope, ref)
	if err != nil {
		return nil, "", err
	}
	def, err := s.definitionFromRecord(record)
	if err != nil {
		return nil, "", err
	}
	if err := s.ensureMirror(def); err != nil {
		return nil, "", err
	}
	return &def.Spec, s.definitionPathFor(def), nil
}

func (s *WorkflowDefinitionService) List(ctx context.Context) ([]WorkflowDefinitionSummary, error) {
	return s.ListInWorkspace(ctx, coreworkspace.Context{})
}

func (s *WorkflowDefinitionService) ListInWorkspace(ctx context.Context, scope coreworkspace.Context) ([]WorkflowDefinitionSummary, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("workflow definition store is not configured")
	}
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return nil, err
	}
	records, err := s.store.LoadWorkflowDefinitionsInScope(ctx, scope)
	if err != nil {
		return nil, err
	}
	summaries := make([]WorkflowDefinitionSummary, 0, len(records))
	for _, record := range records {
		summary, err := s.summaryFromRecord(record)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func (s *WorkflowDefinitionService) Get(ctx context.Context, id string) (WorkflowDefinition, error) {
	return s.GetInWorkspace(ctx, coreworkspace.Context{}, id)
}

func (s *WorkflowDefinitionService) GetInWorkspace(ctx context.Context, scope coreworkspace.Context, id string) (WorkflowDefinition, error) {
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	record, err := s.getRecordByIDInWorkspace(ctx, scope, id)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	def, err := s.definitionFromRecord(record)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if err := s.ensureMirror(def); err != nil {
		return WorkflowDefinition{}, err
	}
	return def, nil
}

func (s *WorkflowDefinitionService) Create(ctx context.Context, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	return s.CreateInWorkspace(ctx, coreworkspace.Context{}, spec)
}

func (s *WorkflowDefinitionService) CreateInWorkspace(ctx context.Context, scope coreworkspace.Context, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	if s == nil || s.store == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definition store is not configured")
	}
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	prepared, specJSON, err := prepareWorkflowDefinitionSpec(spec)
	if err != nil {
		return WorkflowDefinition{}, fmt.Errorf("%w: %v", ErrWorkflowDefinitionInvalid, err)
	}
	now := time.Now().UTC()
	record := WorkflowDefinitionRecord{
		ID:          uuid.NewString(),
		WorkspaceID: string(scope.WorkspaceID),
		ProjectID:   string(scope.ProjectID),
		Name:        prepared.Name,
		SpecJSON:    string(specJSON),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	def, err := workflowDefinitionFromRecord(record, prepared)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := insertWorkflowDefinitionTx(ctx, tx, record); err != nil {
		return WorkflowDefinition{}, err
	}
	if err := s.ensureMirror(def); err != nil {
		return WorkflowDefinition{}, err
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(s.definitionPathFor(def))
		return WorkflowDefinition{}, translateWorkflowDefinitionDBError(err)
	}
	committed = true
	return def, nil
}

func (s *WorkflowDefinitionService) Update(ctx context.Context, id string, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	return s.UpdateInWorkspace(ctx, coreworkspace.Context{}, id, spec)
}

func (s *WorkflowDefinitionService) UpdateInWorkspace(ctx context.Context, scope coreworkspace.Context, id string, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	if s == nil || s.store == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definition store is not configured")
	}
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	current, err := s.getRecordByIDInWorkspace(ctx, scope, id)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	prepared, specJSON, err := prepareWorkflowDefinitionSpec(spec)
	if err != nil {
		return WorkflowDefinition{}, fmt.Errorf("%w: %v", ErrWorkflowDefinitionInvalid, err)
	}
	now := time.Now().UTC()
	updated := WorkflowDefinitionRecord{
		ID:          current.ID,
		WorkspaceID: string(scope.WorkspaceID),
		ProjectID:   string(scope.ProjectID),
		Name:        prepared.Name,
		SpecJSON:    string(specJSON),
		CreatedAt:   current.CreatedAt,
		UpdatedAt:   now,
	}
	def, err := workflowDefinitionFromRecord(updated, prepared)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := updateWorkflowDefinitionTx(ctx, tx, updated); err != nil {
		return WorkflowDefinition{}, err
	}
	if err := s.ensureMirror(def); err != nil {
		return WorkflowDefinition{}, err
	}
	if err := tx.Commit(); err != nil {
		if restoreErr := s.writeMirrorForRecord(current); restoreErr != nil {
			return WorkflowDefinition{}, fmt.Errorf("commit workflow definition update: %w (restore mirror: %v)", err, restoreErr)
		}
		return WorkflowDefinition{}, translateWorkflowDefinitionDBError(err)
	}
	committed = true
	return def, nil
}

func (s *WorkflowDefinitionService) Delete(ctx context.Context, id string) error {
	return s.DeleteInWorkspace(ctx, coreworkspace.Context{}, id)
}

func (s *WorkflowDefinitionService) DeleteInWorkspace(ctx context.Context, scope coreworkspace.Context, id string) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("workflow definition store is not configured")
	}
	scope, err := normalizeDefinitionScope(scope)
	if err != nil {
		return err
	}
	current, err := s.getRecordByIDInWorkspace(ctx, scope, id)
	if err != nil {
		return err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := deleteWorkflowDefinitionTx(ctx, tx, current); err != nil {
		return err
	}
	if err := os.Remove(s.definitionPathFor(WorkflowDefinition{ID: current.ID, WorkspaceID: current.WorkspaceID, ProjectID: current.ProjectID})); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := tx.Commit(); err != nil {
		if restoreErr := s.writeMirrorForRecord(current); restoreErr != nil {
			return fmt.Errorf("commit workflow definition delete: %w (restore mirror: %v)", err, restoreErr)
		}
		return translateWorkflowDefinitionDBError(err)
	}
	committed = true
	return nil
}
