package client

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *Client) TaskWaiting(ctx context.Context, project, forAddress string, limit int) (*api.TaskWaiting, error) {
	q := url.Values{"project": {project}}
	if forAddress != "" {
		q.Set("for", forAddress)
	}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.TaskWaiting
	err := c.do(ctx, http.MethodGet, "/v1/tasks/waiting", q, nil, &out)
	if e, ok := AsError(err); ok && ((e.Status == 404 && (e.Code != "not_found" || strings.HasPrefix(e.Message, "no route for "))) || e.Status == 405) {
		return nil, &Error{Status: 501, Code: "unsupported", Message: "this Hub does not provide waiting tasks", Suggestion: "upgrade the workspace Hub"}
	}
	return &out, err
}
