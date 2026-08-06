package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coreknowledge "github.com/diasYuri/agentflow/internal/core/knowledge"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

type Client struct {
	socketPath string
	http       *http.Client
}

func (c *Client) IngestKnowledge(ctx context.Context, scope coreworkspace.Context, input KnowledgeIngestRequest) (appknowledge.IngestResult, error) {
	var out appknowledge.IngestResult
	err := c.do(ctx, http.MethodPost, knowledgePath(scope, "items"), input, &out)
	return out, err
}

func (c *Client) ListKnowledge(ctx context.Context, scope coreworkspace.Context) ([]coreknowledge.Item, error) {
	var out struct {
		Items []coreknowledge.Item `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, knowledgePath(scope, "items"), nil, &out)
	return out.Items, err
}

func (c *Client) SearchKnowledge(ctx context.Context, scope coreworkspace.Context, query string) ([]appknowledge.Selection, error) {
	var out struct {
		Results []appknowledge.Selection `json:"results"`
	}
	path := knowledgePath(scope, "search")
	if strings.Contains(path, "?") {
		path += "&"
	} else {
		path += "?"
	}
	path += "q=" + url.QueryEscape(query)
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out.Results, err
}

func (c *Client) RemoveKnowledge(ctx context.Context, scope coreworkspace.Context, id string) (coreknowledge.Item, error) {
	var out coreknowledge.Item
	err := c.do(ctx, http.MethodDelete, knowledgePath(scope, "items/"+url.PathEscape(id)), nil, &out)
	return out, err
}

func (c *Client) RebuildKnowledgeIndex(ctx context.Context, scope coreworkspace.Context) error {
	return c.do(ctx, http.MethodPost, knowledgePath(scope, "reindex"), nil, nil)
}

func (c *Client) CreateKnowledgeSkill(ctx context.Context, scope coreworkspace.Context, input KnowledgeSkillRequest) (coreknowledge.Skill, error) {
	var out coreknowledge.Skill
	err := c.do(ctx, http.MethodPost, knowledgePath(scope, "skills"), input, &out)
	return out, err
}

func (c *Client) ListKnowledgeSkills(ctx context.Context, scope coreworkspace.Context) ([]coreknowledge.Skill, error) {
	var out struct {
		Skills []coreknowledge.Skill `json:"skills"`
	}
	err := c.do(ctx, http.MethodGet, knowledgePath(scope, "skills"), nil, &out)
	return out.Skills, err
}

func (c *Client) KnowledgeSkillAction(ctx context.Context, scope coreworkspace.Context, id, action string) (coreknowledge.Skill, error) {
	var out coreknowledge.Skill
	err := c.do(ctx, http.MethodPost, knowledgePath(scope, "skills/"+url.PathEscape(id)+"/"+url.PathEscape(action)), nil, &out)
	return out, err
}

func (c *Client) GrantKnowledgeRole(ctx context.Context, scope coreworkspace.Context, membership coreknowledge.Membership) error {
	return c.do(ctx, http.MethodPost, knowledgePath(scope, "members"), membership, nil)
}

func (c *Client) ListKnowledgeRoles(ctx context.Context, scope coreworkspace.Context) ([]coreknowledge.Membership, error) {
	var out struct {
		Members []coreknowledge.Membership `json:"members"`
	}
	err := c.do(ctx, http.MethodGet, knowledgePath(scope, "members"), nil, &out)
	return out.Members, err
}

func (c *Client) RevokeKnowledgeRole(ctx context.Context, scope coreworkspace.Context, principal string) error {
	path := knowledgePath(scope, "members")
	if strings.Contains(path, "?") {
		path += "&"
	} else {
		path += "?"
	}
	return c.do(ctx, http.MethodDelete, path+"principal="+url.QueryEscape(principal), nil, nil)
}

type KnowledgeIngestRequest struct {
	Kind            coreknowledge.ItemKind       `json:"kind"`
	Title           string                       `json:"title"`
	Content         string                       `json:"content"`
	Classification  coreknowledge.Classification `json:"classification"`
	Source          coreknowledge.SourceKind     `json:"source"`
	SourceReference string                       `json:"source_reference"`
}

type KnowledgeSkillRequest struct {
	Name            string                       `json:"name"`
	Instructions    string                       `json:"instructions"`
	Permissions     []string                     `json:"permissions"`
	Classification  coreknowledge.Classification `json:"classification"`
	Source          coreknowledge.SourceKind     `json:"source"`
	SourceReference string                       `json:"source_reference"`
	Evidence        []coreknowledge.TestEvidence `json:"evidence"`
}

func knowledgePath(scope coreworkspace.Context, suffix string) string {
	scope = scope.Normalize()
	path := "/v1/knowledge/" + suffix
	query := url.Values{}
	if scope.WorkspaceID != coreworkspace.DefaultWorkspaceID {
		query.Set("workspace_id", string(scope.WorkspaceID))
	}
	if scope.ProjectID != "" {
		query.Set("project_id", string(scope.ProjectID))
	}
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return path
}

func NewClient(socketPath string) *Client {
	if socketPath == "" {
		socketPath = DefaultConfig().SocketPath
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		socketPath: socketPath,
		http:       &http.Client{Transport: transport, Timeout: 30 * time.Second},
	}
}

func (c *Client) Status(ctx context.Context) (DaemonStatus, error) {
	var out DaemonStatus
	err := c.do(ctx, http.MethodGet, "/v1/daemon/status", nil, &out)
	return out, err
}

func (c *Client) Stop(ctx context.Context) (StopResponse, error) {
	var out StopResponse
	err := c.do(ctx, http.MethodPost, "/v1/daemon/stop", nil, &out)
	return out, err
}

func (c *Client) RunWorkflow(ctx context.Context, req RunWorkflowRequest) (RunWorkflowResponse, error) {
	var out RunWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows", req, &out)
	return out, err
}

// RegisterHealJob tells the daemon to enroll a heal job
// for a completed (or failed) run. The daemon writes the
// on-disk marker and, when the run finishes in a
// healable terminal state, the HealSupervisor picks it
// up and runs the heal automatically. Goal commands
// call this after the launch RPC; the response includes
// the persisted HealJob so the CLI can confirm the
// daemon saw the request.
func (c *Client) RegisterHealJob(ctx context.Context, job HealJob) (RegisterHealJobResponse, error) {
	var out RegisterHealJobResponse
	err := c.do(ctx, http.MethodPost, "/v1/heal-jobs", job, &out)
	return out, err
}

// ListHealJobs returns the daemon's current heal queue.
// Used by `agentflow heal list` and tests.
func (c *Client) ListHealJobs(ctx context.Context) (ListHealJobsResponse, error) {
	var out ListHealJobsResponse
	err := c.do(ctx, http.MethodGet, "/v1/heal-jobs", nil, &out)
	return out, err
}

func (c *Client) ListWorkflows(ctx context.Context) (ListWorkflowsResponse, error) {
	var out ListWorkflowsResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows", nil, &out)
	return out, err
}

func (c *Client) ListWorkflowDefinitions(ctx context.Context) (WorkflowDefinitionsResponse, error) {
	return c.ListWorkflowDefinitionsInWorkspace(ctx, coreworkspace.Context{})
}

func (c *Client) ListWorkflowDefinitionsInWorkspace(ctx context.Context, scope coreworkspace.Context) (WorkflowDefinitionsResponse, error) {
	var out WorkflowDefinitionsResponse
	err := c.do(ctx, http.MethodGet, workflowDefinitionsPath(scope, ""), nil, &out)
	return out, err
}

func (c *Client) CreateWorkflowDefinition(ctx context.Context, spec coreworkflow.WorkflowSpec) (WorkflowDefinitionResponse, error) {
	return c.CreateWorkflowDefinitionInWorkspace(ctx, coreworkspace.Context{}, spec)
}

func (c *Client) CreateWorkflowDefinitionInWorkspace(ctx context.Context, scope coreworkspace.Context, spec coreworkflow.WorkflowSpec) (WorkflowDefinitionResponse, error) {
	var out WorkflowDefinitionResponse
	err := c.do(ctx, http.MethodPost, workflowDefinitionsPath(scope, ""), spec, &out)
	return out, err
}

func (c *Client) WorkflowDefinition(ctx context.Context, id string) (WorkflowDefinitionResponse, error) {
	return c.WorkflowDefinitionInWorkspace(ctx, coreworkspace.Context{}, id)
}

func (c *Client) WorkflowDefinitionInWorkspace(ctx context.Context, scope coreworkspace.Context, id string) (WorkflowDefinitionResponse, error) {
	var out WorkflowDefinitionResponse
	err := c.do(ctx, http.MethodGet, workflowDefinitionsPath(scope, id), nil, &out)
	return out, err
}

func (c *Client) UpdateWorkflowDefinition(ctx context.Context, id string, spec coreworkflow.WorkflowSpec) (WorkflowDefinitionResponse, error) {
	return c.UpdateWorkflowDefinitionInWorkspace(ctx, coreworkspace.Context{}, id, spec)
}

func (c *Client) UpdateWorkflowDefinitionInWorkspace(ctx context.Context, scope coreworkspace.Context, id string, spec coreworkflow.WorkflowSpec) (WorkflowDefinitionResponse, error) {
	var out WorkflowDefinitionResponse
	err := c.do(ctx, http.MethodPut, workflowDefinitionsPath(scope, id), spec, &out)
	return out, err
}

func (c *Client) DeleteWorkflowDefinition(ctx context.Context, id string) error {
	return c.DeleteWorkflowDefinitionInWorkspace(ctx, coreworkspace.Context{}, id)
}

func (c *Client) DeleteWorkflowDefinitionInWorkspace(ctx context.Context, scope coreworkspace.Context, id string) error {
	return c.do(ctx, http.MethodDelete, workflowDefinitionsPath(scope, id), nil, nil)
}

func workflowDefinitionsPath(scope coreworkspace.Context, id string) string {
	scope = scope.Normalize()
	path := "/v1/workflow-definitions"
	if id != "" {
		path += "/" + url.PathEscape(id)
	}
	query := url.Values{}
	if scope.WorkspaceID != coreworkspace.DefaultWorkspaceID {
		query.Set("workspace_id", string(scope.WorkspaceID))
	}
	if scope.ProjectID != "" {
		query.Set("project_id", string(scope.ProjectID))
	}
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return path
}

func (c *Client) WorkflowStatus(ctx context.Context, runID string) (RunWorkflowResponse, error) {
	var out RunWorkflowResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID, nil, &out)
	return out, err
}

func (c *Client) WorkflowLogs(ctx context.Context, runID string) (LogsResponse, error) {
	var out LogsResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/logs", nil, &out)
	return out, err
}

func (c *Client) WorkflowEvents(ctx context.Context, runID string, cursor int, limit int) (WorkflowEventsResponse, error) {
	var out WorkflowEventsResponse
	query := fmt.Sprintf("?cursor=%d&limit=%d", cursor, limit)
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/events"+query, nil, &out)
	return out, err
}

func (c *Client) CancelWorkflow(ctx context.Context, runID string) (CancelWorkflowResponse, error) {
	var out CancelWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows/"+runID+"/cancel", nil, &out)
	return out, err
}

func (c *Client) PauseWorkflow(ctx context.Context, runID string) (PauseWorkflowResponse, error) {
	var out PauseWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows/"+runID+"/pause", nil, &out)
	return out, err
}

func (c *Client) ResumeWorkflow(ctx context.Context, runID string) (ResumeWorkflowResponse, error) {
	var out ResumeWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows/"+runID+"/resume", nil, &out)
	return out, err
}

func (c *Client) ApproveWorkflow(ctx context.Context, runID string) (ApproveWorkflowResponse, error) {
	var out ApproveWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows/"+runID+"/approve", nil, &out)
	return out, err
}

func (c *Client) RejectWorkflow(ctx context.Context, runID string) (RejectWorkflowResponse, error) {
	var out RejectWorkflowResponse
	err := c.do(ctx, http.MethodPost, "/v1/workflows/"+runID+"/reject", nil, &out)
	return out, err
}

func (c *Client) WorkflowArtifacts(ctx context.Context, runID string) (WorkflowArtifactsResponse, error) {
	var out WorkflowArtifactsResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/artifacts", nil, &out)
	return out, err
}

func (c *Client) WorkflowArtifact(ctx context.Context, runID string, artifactID string) (WorkflowArtifactResponse, error) {
	var out WorkflowArtifactResponse
	path := "/v1/workflows/" + runID + "/artifacts/" + url.PathEscape(artifactID)
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *Client) WorkflowArtifactPath(ctx context.Context, runID string, artifactID string) (string, error) {
	var out map[string]string
	path := "/v1/workflows/" + runID + "/artifact-path?artifact_id=" + url.QueryEscape(artifactID)
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return "", err
	}
	return out["path"], nil
}

func (c *Client) WorkflowNodes(ctx context.Context, runID string) (WorkflowNodesResponse, error) {
	var out WorkflowNodesResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/nodes", nil, &out)
	return out, err
}

func (c *Client) WorkflowNode(ctx context.Context, runID string, nodeID string) (WorkflowNodeResponse, error) {
	var out WorkflowNodeResponse
	path := "/v1/workflows/" + runID + "/nodes/" + url.PathEscape(nodeID)
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *Client) WorkflowPlan(ctx context.Context, runID string) (WorkflowPlanResponse, error) {
	var out WorkflowPlanResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/plan", nil, &out)
	return out, err
}

func (c *Client) WorkflowSummary(ctx context.Context, runID string) (WorkflowSummaryResponse, error) {
	var out WorkflowSummaryResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/summary", nil, &out)
	return out, err
}

func (c *Client) WorkflowTimeline(ctx context.Context, runID string, cursor int, limit int) (WorkflowTimelineResponse, error) {
	var out WorkflowTimelineResponse
	query := fmt.Sprintf("?cursor=%d&limit=%d", cursor, limit)
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/timeline"+query, nil, &out)
	return out, err
}

func (c *Client) WorkflowInspect(ctx context.Context, runID string) (WorkflowInspectResponse, error) {
	var out WorkflowInspectResponse
	err := c.do(ctx, http.MethodGet, "/v1/workflows/"+runID+"/inspect", nil, &out)
	return out, err
}

func (c *Client) do(ctx context.Context, method string, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return daemonUnavailableError{socketPath: c.socketPath, err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var payload map[string]string
		if err := json.Unmarshal(data, &payload); err == nil && payload["error"] != "" {
			return &HTTPStatusError{StatusCode: resp.StatusCode, Message: payload["error"]}
		}
		return &HTTPStatusError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("agentflowd returned %s", resp.Status)}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

type HTTPStatusError struct {
	StatusCode int
	Message    string
}

func (e *HTTPStatusError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func HTTPStatus(err error) int {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) && statusErr.StatusCode > 0 {
		return statusErr.StatusCode
	}
	return 0
}

type daemonUnavailableError struct {
	socketPath string
	err        error
}

func (e daemonUnavailableError) Error() string {
	return fmt.Sprintf("agentflowd is not running; start it with agentflow daemon start (socket: %s)", e.socketPath)
}

func (e daemonUnavailableError) Unwrap() error {
	return e.err
}

func IsDaemonUnavailable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "agentflowd is not running")
}
