package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SessionRepository persists Session records.
type SessionRepository struct {
	db *sql.DB
}

// NewSessionRepository wires a SessionRepository on top of db.
func NewSessionRepository(db *DB) *SessionRepository {
	return &SessionRepository{db: db.SQL()}
}

// ErrSessionNotFound is returned when no matching session exists.
var ErrSessionNotFound = errors.New("persistence: session not found")

// Create inserts a brand-new session row. CreatedAt/UpdatedAt are
// populated from time.Now if the caller left them zero so the public
// HTTP layer does not have to.
func (r *SessionRepository) Create(ctx context.Context, session Session) (Session, error) {
	if strings.TrimSpace(session.ID) == "" {
		return Session{}, errors.New("persistence: session id is required")
	}
	now := time.Now().UTC()
	if session.CreatedAt.IsZero() {
		session.CreatedAt = now
	}
	if session.UpdatedAt.IsZero() {
		session.UpdatedAt = session.CreatedAt
	}
	if session.Status == "" {
		session.Status = SessionStatusOpen
	}
	if strings.TrimSpace(session.Source) == "" {
		session.Source = "web"
	}
	if strings.TrimSpace(session.WorkspaceID) == "" {
		session.WorkspaceID = "default"
	}
	metaJSON, err := encodeMetadata(session.Metadata)
	if err != nil {
		return Session{}, err
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO sessions (
    id, workspace_id, project_id, project_name, project_path, title, status, provider, model,
    source, external_key, external_workspace_id, external_channel_id, external_thread_id, external_user_id, actor_id, actor_kind,
    created_at, updated_at, last_message_at, metadata
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		session.ID,
		session.WorkspaceID,
		nullableString(session.ProjectID),
		session.ProjectName,
		session.ProjectPath,
		nullableString(session.Title),
		string(session.Status),
		nullableString(session.Provider),
		nullableString(session.Model),
		session.Source,
		nullableString(session.ExternalKey),
		nullableString(session.ExternalWorkspaceID),
		nullableString(session.ExternalChannelID),
		nullableString(session.ExternalThreadID),
		nullableString(session.ExternalUserID),
		nullableString(session.ActorID),
		nullableString(session.ActorKind),
		session.CreatedAt.Format(time.RFC3339Nano),
		session.UpdatedAt.Format(time.RFC3339Nano),
		nullableTime(session.LastMessageAt),
		metaJSON,
	)
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return session, nil
}

// Get returns the session with id.
func (r *SessionRepository) Get(ctx context.Context, id string) (Session, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT `+sessionColumns+`
FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

// GetByExternalKey returns the session associated with a channel adapter key.
func (r *SessionRepository) GetByExternalKey(ctx context.Context, externalKey string) (Session, error) {
	if strings.TrimSpace(externalKey) == "" {
		return Session{}, ErrSessionNotFound
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+sessionColumns+`
FROM sessions WHERE external_key = ?`, externalKey)
	return scanSession(row)
}

// ListByProject returns all sessions for the named project ordered by
// most recently active first. An empty project name returns every
// session in the database.
func (r *SessionRepository) ListByProject(ctx context.Context, projectName string) ([]Session, error) {
	return r.ListByWorkspaceProject(ctx, "default", projectName)
}

func (r *SessionRepository) ListByWorkspaceProject(ctx context.Context, workspaceID, projectName string) ([]Session, error) {
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = "default"
	}
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(projectName) == "" {
		rows, err = r.db.QueryContext(ctx, `
SELECT `+sessionColumns+`
FROM sessions WHERE workspace_id = ?
ORDER BY COALESCE(last_message_at, updated_at) DESC, created_at DESC`, workspaceID)
	} else {
		rows, err = r.db.QueryContext(ctx, `
SELECT `+sessionColumns+`
FROM sessions WHERE workspace_id = ? AND project_name = ? AND project_name IS NOT NULL AND project_name <> ''
ORDER BY COALESCE(last_message_at, updated_at) DESC, created_at DESC`, workspaceID, projectName)
	}
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	var sessions []Session
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// SetProject binds a previously pending session to a concrete project.
func (r *SessionRepository) SetProject(ctx context.Context, id, projectName, projectPath string) error {
	return r.SetWorkspaceProject(ctx, id, "default", "", projectName, projectPath)
}

func (r *SessionRepository) SetWorkspaceProject(ctx context.Context, id, workspaceID, projectID, projectName, projectPath string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("persistence: session id is required")
	}
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = "default"
	}
	if strings.TrimSpace(projectName) == "" {
		return errors.New("persistence: project_name is required")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("persistence: project_path is required")
	}
	res, err := r.db.ExecContext(ctx, `UPDATE sessions SET workspace_id = ?, project_id = ?, project_name = ?, project_path = ?, updated_at = ? WHERE id = ?`,
		workspaceID, nullableString(projectID), projectName, projectPath, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrSessionNotFound
	}
	return nil
}

// UpdateLastMessageAt records when the most recent message landed.
func (r *SessionRepository) UpdateLastMessageAt(ctx context.Context, id string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sessions SET last_message_at = ?, updated_at = ? WHERE id = ?`,
		at.Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

// SetStatus marks a session open or archived.
func (r *SessionRepository) SetStatus(ctx context.Context, id string, status SessionStatus) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sessions SET status = ?, updated_at = ? WHERE id = ?`,
		string(status), time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

// SetTitle updates the human-friendly session title.
func (r *SessionRepository) SetTitle(ctx context.Context, id, title string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?`,
		nullableString(title), time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

// Delete removes a session and all rows that cascade from it.
func (r *SessionRepository) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func (r *SessionRepository) PurgeInactiveBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	value := cutoff.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `DELETE FROM frontend_events WHERE session_id IN (SELECT id FROM sessions WHERE COALESCE(last_message_at, updated_at, created_at) < ?)`, value); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE COALESCE(last_message_at, updated_at, created_at) < ?`, value)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM payload_store
WHERE NOT EXISTS (SELECT 1 FROM messages WHERE messages.payload_ref = payload_store.id)
  AND NOT EXISTS (SELECT 1 FROM tool_calls WHERE tool_calls.request_ref = payload_store.id OR tool_calls.response_ref = payload_store.id)
  AND NOT EXISTS (SELECT 1 FROM frontend_events WHERE frontend_events.payload_ref = payload_store.id)`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func scanSession(scanner rowScanner) (Session, error) {
	var (
		session Session
		projectID, projectName, projectPath, title, provider, model, source, externalKey,
		externalWorkspaceID, externalChannelID, externalThreadID, externalUserID, actorID, actorKind,
		lastMessageAt, metaStr sql.NullString
		createdAt, updatedAt string
	)
	if err := scanner.Scan(
		&session.ID,
		&session.WorkspaceID,
		&projectID,
		&projectName,
		&projectPath,
		&title,
		&session.Status,
		&provider,
		&model,
		&source,
		&externalKey,
		&externalWorkspaceID,
		&externalChannelID,
		&externalThreadID,
		&externalUserID,
		&actorID,
		&actorKind,
		&createdAt,
		&updatedAt,
		&lastMessageAt,
		&metaStr,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrSessionNotFound
		}
		return Session{}, err
	}
	if session.WorkspaceID == "" {
		session.WorkspaceID = "default"
	}
	if projectID.Valid {
		session.ProjectID = projectID.String
	}
	if projectName.Valid {
		session.ProjectName = projectName.String
	}
	if projectPath.Valid {
		session.ProjectPath = projectPath.String
	}
	if title.Valid {
		session.Title = title.String
	}
	if provider.Valid {
		session.Provider = provider.String
	}
	if model.Valid {
		session.Model = model.String
	}
	if source.Valid {
		session.Source = source.String
	}
	if session.Source == "" {
		session.Source = "web"
	}
	if externalKey.Valid {
		session.ExternalKey = externalKey.String
	}
	if externalWorkspaceID.Valid {
		session.ExternalWorkspaceID = externalWorkspaceID.String
	}
	if externalChannelID.Valid {
		session.ExternalChannelID = externalChannelID.String
	}
	if externalThreadID.Valid {
		session.ExternalThreadID = externalThreadID.String
	}
	if externalUserID.Valid {
		session.ExternalUserID = externalUserID.String
	}
	if actorID.Valid {
		session.ActorID = actorID.String
	}
	if actorKind.Valid {
		session.ActorKind = actorKind.String
	}
	t, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return Session{}, fmt.Errorf("parse created_at: %w", err)
	}
	session.CreatedAt = t
	t, err = time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return Session{}, fmt.Errorf("parse updated_at: %w", err)
	}
	session.UpdatedAt = t
	if lastMessageAt.Valid && lastMessageAt.String != "" {
		t, err = time.Parse(time.RFC3339Nano, lastMessageAt.String)
		if err != nil {
			return Session{}, fmt.Errorf("parse last_message_at: %w", err)
		}
		session.LastMessageAt = t
	}
	if metaStr.Valid && metaStr.String != "" {
		if err := json.Unmarshal([]byte(metaStr.String), &session.Metadata); err != nil {
			return Session{}, fmt.Errorf("decode metadata: %w", err)
		}
	}
	return session, nil
}

// rowScanner is the common subset of sql.Row and sql.Rows we use to
// share scan code between query helpers.
type rowScanner interface {
	Scan(dest ...any) error
}

const sessionColumns = `
id, workspace_id, project_id, project_name, project_path, title, status, provider, model,
source, external_key, external_workspace_id, external_channel_id, external_thread_id, external_user_id, actor_id, actor_kind,
created_at, updated_at, last_message_at, metadata`

func encodeMetadata(meta map[string]any) (any, error) {
	if len(meta) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("encode metadata: %w", err)
	}
	return string(data), nil
}

func nullableString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.RFC3339Nano)
}
