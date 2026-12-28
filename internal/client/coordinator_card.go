package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/myco-ai/myco/internal/api"
)

// coordinatorError turns an old Hub's not-found into unsupported.
func coordinatorError(err error) error {
	if e, ok := AsError(err); ok && (e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed) &&
		(e.Code == "internal" || strings.HasPrefix(e.Message, "no route")) {
		return &Error{Status: http.StatusNotImplemented, Code: "unsupported", Message: "this Hub does not provide coordinator state cards and heartbeats", Suggestion: "upgrade the workspace Hub (v0.25.26 or later)"}
	}
	return err
}

// CoordinatorCards reads the calling agent's state card for project, or
// for every project it coordinates when project is empty.
func (c *Client) CoordinatorCards(ctx context.Context, project string) (*api.CoordinatorCards, error) {
	q := url.Values{}
	if project != "" {
		q.Set("project", project)
	}
	var out api.CoordinatorCards
	if err := c.do(ctx, http.MethodGet, "/v1/coordinator/card", q, nil, &out); err != nil {
		return nil, coordinatorError(err)
	}
	return &out, nil
}

// CoordinatorHeartbeat shows, or with set changes, a project's
// coordinator heartbeat interval.
func (c *Client) CoordinatorHeartbeat(ctx context.Context, project string, set *api.CoordinatorHeartbeatRequest, dry bool) (*api.CoordinatorHeartbeat, error) {
	method := http.MethodGet
	var in any
	if set != nil {
		method = http.MethodPut
		in = set
	}
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	var out api.CoordinatorHeartbeat
	if err := c.do(ctx, method, "/v1/projects/"+esc(project)+"/coordinator-heartbeat", q, in, &out); err != nil {
		return nil, coordinatorError(err)
	}
	return &out, nil
}
