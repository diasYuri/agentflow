package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("channel identity mapping not found")

type Store struct{ db *sql.DB }

func Open(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("channel sqlite path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if _, err := db.ExecContext(ctx, `PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;
CREATE TABLE IF NOT EXISTS channel_identity_mappings (
 id TEXT PRIMARY KEY, channel TEXT NOT NULL, external_workspace_id TEXT NOT NULL,
 external_user_id TEXT NOT NULL, workspace_id TEXT NOT NULL, revoked_at TEXT, value_json TEXT NOT NULL,
 UNIQUE(channel, external_workspace_id, external_user_id)
);
CREATE INDEX IF NOT EXISTS idx_channel_mappings_channel ON channel_identity_mappings(channel, workspace_id);`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) CreateChannelIdentityMapping(ctx context.Context, value corechannel.IdentityMapping) error {
	if err := value.Validate(); err != nil {
		return err
	}
	value.RevokedAt = time.Time{}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revokedAt sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM channel_identity_mappings WHERE channel = ? AND external_workspace_id = ? AND external_user_id = ?`, value.Channel, value.ExternalWorkspaceID, value.ExternalUserID).Scan(&revokedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, `INSERT INTO channel_identity_mappings (id, channel, external_workspace_id, external_user_id, workspace_id, revoked_at, value_json) VALUES (?, ?, ?, ?, ?, ?, ?)`, value.ID, value.Channel, value.ExternalWorkspaceID, value.ExternalUserID, value.WorkspaceID, nil, data)
	case err != nil:
		return err
	case !revokedAt.Valid:
		return fmt.Errorf("channel identity mapping already exists")
	default:
		_, err = tx.ExecContext(ctx, `UPDATE channel_identity_mappings SET id = ?, workspace_id = ?, revoked_at = NULL, value_json = ? WHERE channel = ? AND external_workspace_id = ? AND external_user_id = ?`, value.ID, value.WorkspaceID, data, value.Channel, value.ExternalWorkspaceID, value.ExternalUserID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListChannelIdentityMappings(ctx context.Context, channel string) ([]corechannel.IdentityMapping, error) {
	query, args := `SELECT value_json FROM channel_identity_mappings`, []any{}
	if strings.TrimSpace(channel) != "" {
		query += ` WHERE channel = ?`
		args = append(args, strings.TrimSpace(channel))
	}
	query += ` ORDER BY channel, external_workspace_id, external_user_id`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []corechannel.IdentityMapping{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value corechannel.IdentityMapping
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) ResolveChannelIdentityMapping(ctx context.Context, channel, externalWorkspaceID, externalUserID string) (corechannel.IdentityMapping, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM channel_identity_mappings WHERE channel = ? AND external_workspace_id = ? AND external_user_id = ? AND revoked_at IS NULL`, strings.TrimSpace(channel), strings.TrimSpace(externalWorkspaceID), strings.TrimSpace(externalUserID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return corechannel.IdentityMapping{}, ErrNotFound
	}
	if err != nil {
		return corechannel.IdentityMapping{}, err
	}
	var value corechannel.IdentityMapping
	if err := json.Unmarshal(raw, &value); err != nil {
		return corechannel.IdentityMapping{}, err
	}
	return value, nil
}

func (s *Store) RevokeChannelIdentityMapping(ctx context.Context, id string) error {
	value, err := s.mapping(ctx, id)
	if err != nil {
		return err
	}
	value.RevokedAt = time.Now().UTC()
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE channel_identity_mappings SET revoked_at = ?, value_json = ? WHERE id = ?`, value.RevokedAt.Format(time.RFC3339Nano), raw, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) mapping(ctx context.Context, id string) (corechannel.IdentityMapping, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM channel_identity_mappings WHERE id = ?`, strings.TrimSpace(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return corechannel.IdentityMapping{}, ErrNotFound
	}
	if err != nil {
		return corechannel.IdentityMapping{}, err
	}
	var value corechannel.IdentityMapping
	if err := json.Unmarshal(raw, &value); err != nil {
		return corechannel.IdentityMapping{}, err
	}
	return value, nil
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.Format(time.RFC3339Nano)
}
