package daemon

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const sqliteTimestampLayout = time.RFC3339Nano

func containsIgnoreCase(value string, substr string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(substr))
}

func parseSQLiteTimestamp(fieldName string, entityLabel string, entityID string, value string) (time.Time, error) {
	parsed, err := time.Parse(sqliteTimestampLayout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse %s for %s %q: %w", fieldName, entityLabel, entityID, err)
	}
	return parsed, nil
}

func parseOptionalSQLiteTimestamp(fieldName string, entityID string, value sql.NullString) (time.Time, error) {
	if !value.Valid || value.String == "" {
		return time.Time{}, nil
	}
	return parseSQLiteTimestamp(fieldName, "run", entityID, value.String)
}

func assignNullString(dst *string, value sql.NullString) {
	if value.Valid {
		*dst = value.String
	}
}

func assignNullInt(dst *int, value sql.NullInt64) {
	if value.Valid {
		*dst = int(value.Int64)
	}
}

func assignBoolFromNullInt(dst *bool, value sql.NullInt64) {
	if value.Valid {
		*dst = value.Int64 != 0
	}
}

func decodeJSONArray[T any](raw sql.NullString, target *[]T) {
	if !raw.Valid || raw.String == "" {
		return
	}
	_ = json.Unmarshal([]byte(raw.String), target)
}

func decodeRequest(raw sql.NullString) *RunWorkflowRequest {
	if !raw.Valid || raw.String == "" {
		return nil
	}
	req := &RunWorkflowRequest{}
	if err := json.Unmarshal([]byte(raw.String), req); err != nil {
		return nil
	}
	return req
}

func marshalJSONOrEmpty(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func formatSQLiteTimestamp(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC().Format(sqliteTimestampLayout)
}
