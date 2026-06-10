package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/diasYuri/agentflow/internal/core/workflow"
)

var ErrWorkflowDefinitionConflict = errors.New("workflow definition conflict")
var ErrWorkflowDefinitionInvalid = errors.New("workflow definition invalid")

type WorkflowDefinitionRecord struct {
	ID        string
	Name      string
	SpecJSON  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type WorkflowDefinition struct {
	ID          string                         `json:"id"`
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
	record, err := s.lookupRecord(ctx, ref)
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
	return &def.Spec, s.definitionPath(def.ID), nil
}

func (s *WorkflowDefinitionService) List(ctx context.Context) ([]WorkflowDefinitionSummary, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("workflow definition store is not configured")
	}
	records, err := s.store.LoadWorkflowDefinitions(ctx)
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
	record, err := s.getRecordByID(ctx, id)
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
	if s == nil || s.store == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definition store is not configured")
	}
	prepared, specJSON, err := prepareWorkflowDefinitionSpec(spec)
	if err != nil {
		return WorkflowDefinition{}, fmt.Errorf("%w: %v", ErrWorkflowDefinitionInvalid, err)
	}
	now := time.Now().UTC()
	record := WorkflowDefinitionRecord{
		ID:        uuid.NewString(),
		Name:      prepared.Name,
		SpecJSON:  string(specJSON),
		CreatedAt: now,
		UpdatedAt: now,
	}
	def, err := workflowDefinitionFromSpec(record.ID, record.Name, prepared, record.CreatedAt, record.UpdatedAt)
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
		_ = os.Remove(s.definitionPath(def.ID))
		return WorkflowDefinition{}, translateWorkflowDefinitionDBError(err)
	}
	committed = true
	return def, nil
}

func (s *WorkflowDefinitionService) Update(ctx context.Context, id string, spec workflow.WorkflowSpec) (WorkflowDefinition, error) {
	if s == nil || s.store == nil {
		return WorkflowDefinition{}, fmt.Errorf("workflow definition store is not configured")
	}
	current, err := s.getRecordByID(ctx, id)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	prepared, specJSON, err := prepareWorkflowDefinitionSpec(spec)
	if err != nil {
		return WorkflowDefinition{}, fmt.Errorf("%w: %v", ErrWorkflowDefinitionInvalid, err)
	}
	now := time.Now().UTC()
	updated := WorkflowDefinitionRecord{
		ID:        current.ID,
		Name:      prepared.Name,
		SpecJSON:  string(specJSON),
		CreatedAt: current.CreatedAt,
		UpdatedAt: now,
	}
	def, err := workflowDefinitionFromSpec(updated.ID, updated.Name, prepared, updated.CreatedAt, updated.UpdatedAt)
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
	if s == nil || s.store == nil {
		return fmt.Errorf("workflow definition store is not configured")
	}
	current, err := s.getRecordByID(ctx, id)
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
	if err := deleteWorkflowDefinitionTx(ctx, tx, id); err != nil {
		return err
	}
	if err := os.Remove(s.definitionPath(id)); err != nil && !os.IsNotExist(err) {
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
