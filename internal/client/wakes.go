package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/myco-ai/myco/internal/api"
)

func wakeError(e error) error {
	if ce, ok := AsError(e); ok && ce.Status == 404 && (ce.Code == "internal" || strings.Contains(ce.Message, "not enabled") || strings.Contains(ce.Message, "404 page")) {
		ce.Code = "unsupported"
		ce.Message = "this Hub does not provide wakeups"
		ce.Suggestion = "ask an administrator to upgrade the Hub"
		ce.Retryable = false
	}
	return e
}
func (c *Client) Wakes(ctx context.Context, agent string) (*api.WakeList, error) {
	return c.WakesInProject(ctx, agent, "")
}
func (c *Client) WakesInProject(ctx context.Context, agent, project string) (*api.WakeList, error) {
	var out api.WakeList
	e := c.do(ctx, http.MethodGet, "/v1/wakes", url.Values{"agent": {agent}, "project": {project}}, nil, &out)
	return &out, wakeError(e)
}
func (c *Client) Wake(ctx context.Context, id string) (*api.Wake, error) {
	var out api.Wake
	e := c.do(ctx, http.MethodGet, "/v1/wakes/"+esc(id), nil, nil, &out)
	return &out, wakeError(e)
}
func (c *Client) AddWake(ctx context.Context, agent string, in api.WakeInput, dry bool) (*api.WakeResult, error) {
	var out api.WakeResult
	q := dryQuery(dry)
	if q == nil {
		q = url.Values{}
	}
	q.Set("agent", agent)
	e := c.do(ctx, http.MethodPost, "/v1/wakes", q, in, &out)
	return &out, wakeError(e)
}
func (c *Client) ChangeWake(ctx context.Context, id, action string, dry bool) (*api.WakeResult, error) {
	var out api.WakeResult
	method := http.MethodPatch
	path := "/v1/wakes/" + esc(id)
	var in any
	switch action {
	case "remove":
		method = http.MethodDelete
	case "run":
		method = http.MethodPost
		path += "/run"
	case "pause", "resume":
		enabled := action == "resume"
		in = api.WakePatch{Enabled: &enabled}
	}
	e := c.do(ctx, method, path, dryQuery(dry), in, &out)
	return &out, wakeError(e)
}
func (c *Client) WakePolicy(ctx context.Context, agent string, policy *string, dry bool) (*api.WakePolicy, error) {
	var out api.WakePolicy
	q := dryQuery(dry)
	if q == nil {
		q = url.Values{}
	}
	q.Set("agent", agent)
	method := http.MethodGet
	var in any
	if policy != nil {
		method = http.MethodPatch
		in = api.WakePolicy{Policy: *policy}
	}
	e := c.do(ctx, method, "/v1/wakes/policy", q, in, &out)
	return &out, wakeError(e)
}
