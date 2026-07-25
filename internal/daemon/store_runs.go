package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

func (s *SQLiteRunStore) LoadRuns(ctx context.Context) ([]WorkflowRun, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, workflow, run_dir, status, started_at, finished_at, error, current_step, completed_steps, pending_steps, total_steps, terminal_error, failure_reason, recent_events, paused_at, approval_at, pause_reason, approval_node_id, approval_message, resume_count, request_json, tag, priority, queued_at, resume_queued, source, workspace_id, project_id, project_name
FROM workflow_runs
ORDER BY started_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	runs, err := scanWorkflowRunRows(rows)
	if err != nil {
		return nil, err
	}
	return runs, rows.Err()
}

func scanWorkflowRunRows(rows *sql.Rows) ([]WorkflowRun, error) {
	var runs []WorkflowRun
	for rows.Next() {
		run, err := scanWorkflowRunRow(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func scanWorkflowRunRow(row rowScanner) (WorkflowRun, error) {
	var run WorkflowRun
	var startedAt string
	var finishedAt, pausedAt, approvalAt sql.NullString
	var completedSteps, pendingSteps, recentEvents sql.NullString
	var runError, currentStep, terminalError, failureReason sql.NullString
	var pauseReason, approvalNodeID, approvalMessage, requestJSON sql.NullString
	var tag sql.NullString
	var totalSteps, resumeCount sql.NullInt64
	var priority sql.NullInt64
	var queuedAt sql.NullString
	var resumeQueued sql.NullInt64
	var source string
	var projectID, projectName sql.NullString
	if err := row.Scan(
		&run.ID, &run.Workflow, &run.RunDir, &run.Status,
		&startedAt, &finishedAt, &runError,
		&currentStep, &completedSteps, &pendingSteps,
		&totalSteps, &terminalError, &failureReason, &recentEvents,
		&pausedAt, &approvalAt, &pauseReason, &approvalNodeID, &approvalMessage, &resumeCount, &requestJSON, &tag,
		&priority, &queuedAt, &resumeQueued,
		&source,
		&run.WorkspaceID, &projectID, &projectName,
	); err != nil {
		return WorkflowRun{}, err
	}
	run.Source = corerun.RunSource(source).Normalize()
	assignNullString(&run.ProjectID, projectID)
	assignNullString(&run.ProjectName, projectName)
	assignNullString(&run.Error, runError)
	assignNullString(&run.CurrentStep, currentStep)
	assignNullString(&run.TerminalError, terminalError)
	assignNullString(&run.FailureReason, failureReason)
	assignNullString(&run.Tag, tag)
	assignNullInt(&run.Priority, priority)
	if value, err := parseOptionalSQLiteTimestamp("queued_at", run.ID, queuedAt); err != nil {
		return WorkflowRun{}, err
	} else {
		run.QueuedAt = value
	}
	assignBoolFromNullInt(&run.ResumeQueued, resumeQueued)
	parsedStartedAt, err := parseSQLiteTimestamp("started_at", "run", run.ID, startedAt)
	if err != nil {
		return WorkflowRun{}, err
	}
	run.StartedAt = parsedStartedAt
	if value, err := parseOptionalSQLiteTimestamp("finished_at", run.ID, finishedAt); err != nil {
		return WorkflowRun{}, err
	} else {
		run.FinishedAt = value
	}
	if value, err := parseOptionalSQLiteTimestamp("paused_at", run.ID, pausedAt); err != nil {
		return WorkflowRun{}, err
	} else {
		run.PausedAt = value
	}
	if value, err := parseOptionalSQLiteTimestamp("approval_at", run.ID, approvalAt); err != nil {
		return WorkflowRun{}, err
	} else {
		run.ApprovalAt = value
	}
	assignNullString(&run.PauseReason, pauseReason)
	assignNullString(&run.ApprovalNodeID, approvalNodeID)
	assignNullString(&run.ApprovalMessage, approvalMessage)
	assignNullInt(&run.ResumeCount, resumeCount)
	decodeJSONArray(completedSteps, &run.CompletedSteps)
	decodeJSONArray(pendingSteps, &run.PendingSteps)
	assignNullInt(&run.TotalSteps, totalSteps)
	decodeJSONArray(recentEvents, &run.RecentEvents)
	run.Request = decodeRequest(requestJSON)
	return run, nil
}

func (s *SQLiteRunStore) UpsertRun(ctx context.Context, run WorkflowRun) error {
	var requestJSON any
	if run.Request != nil {
		if data, err := json.Marshal(run.Request); err == nil {
			requestJSON = string(data)
		}
	}
	source := string(run.Source.Normalize())
	_, err := s.db.ExecContext(ctx, `
INSERT INTO workflow_runs (id, workflow, run_dir, status, started_at, finished_at, error, current_step, completed_steps, pending_steps, total_steps, terminal_error, failure_reason, recent_events, paused_at, approval_at, pause_reason, approval_node_id, approval_message, resume_count, request_json, tag, priority, queued_at, resume_queued, source, workspace_id, project_id, project_name)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	workflow = excluded.workflow,
	run_dir = excluded.run_dir,
	status = excluded.status,
	started_at = excluded.started_at,
	finished_at = excluded.finished_at,
	error = excluded.error,
	current_step = excluded.current_step,
	completed_steps = excluded.completed_steps,
	pending_steps = excluded.pending_steps,
	total_steps = excluded.total_steps,
	terminal_error = excluded.terminal_error,
	failure_reason = excluded.failure_reason,
	recent_events = excluded.recent_events,
	paused_at = excluded.paused_at,
	approval_at = excluded.approval_at,
	pause_reason = excluded.pause_reason,
	approval_node_id = excluded.approval_node_id,
	approval_message = excluded.approval_message,
	resume_count = excluded.resume_count,
	request_json = COALESCE(excluded.request_json, workflow_runs.request_json),
	tag = COALESCE(excluded.tag, workflow_runs.tag),
	priority = excluded.priority,
	queued_at = excluded.queued_at,
	resume_queued = excluded.resume_queued,
	source = excluded.source,
	workspace_id = excluded.workspace_id,
	project_id = excluded.project_id,
	project_name = excluded.project_name`,
		run.ID,
		run.Workflow,
		run.RunDir,
		run.Status,
		run.StartedAt.UTC().Format(time.RFC3339Nano),
		formatSQLiteTimestamp(run.FinishedAt),
		run.Error,
		run.CurrentStep,
		marshalJSONOrEmpty(run.CompletedSteps),
		marshalJSONOrEmpty(run.PendingSteps),
		run.TotalSteps,
		run.TerminalError,
		run.FailureReason,
		marshalJSONOrEmpty(run.RecentEvents),
		formatSQLiteTimestamp(run.PausedAt),
		formatSQLiteTimestamp(run.ApprovalAt),
		run.PauseReason,
		run.ApprovalNodeID,
		run.ApprovalMessage,
		run.ResumeCount,
		requestJSON,
		run.Tag,
		run.Priority,
		formatSQLiteTimestamp(run.QueuedAt),
		boolToSQLiteInt(run.ResumeQueued),
		source,
		firstNonEmpty(run.WorkspaceID, "default"),
		run.ProjectID,
		run.ProjectName,
	)
	return err
}

func boolToSQLiteInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
