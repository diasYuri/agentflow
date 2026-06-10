package daemon

import (
	"net/http"
	"testing"
	"time"
)

func TestServerShouldReturnNotFoundForUnknownWorkflowPostSubresource(t *testing.T) {
	server, manager, dir := newServerRouteFixture(t)
	server = NewServer(server.cfg, manager, time.Unix(1700000000, 0).UTC(), func() {}, nil)

	run := addRunningWorkflowRun(t, manager, dir, "unknown-action-run")
	rr := serveJSONRequest(t, server, http.MethodPost, "/v1/workflows/"+run.ID+"/unknown", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected unknown workflow subresource to return 404, got %d: %s", rr.Code, rr.Body.String())
	}
}
