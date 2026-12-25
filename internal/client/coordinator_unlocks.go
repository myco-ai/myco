package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/myco-ai/myco/internal/api"
)

// unlocksUnsupported turns a Hub without coordinator unlocks (before
// v0.25.26) into an unsupported error.
func unlocksUnsupported(err error) error {
	if e, ok := AsError(err); ok && (e.Status == 404 || e.Status == 405) &&
		(strings.HasPrefix(e.Message, "no route for") || strings.Contains(e.Message, "not enabled") || e.Code == "" || e.Code == "internal") {
		return &Error{Status: 501, Code: "unsupported", Message: "this Hub has no coordinator limits", Suggestion: "upgrade the Hub (sudo myco upgrade)"}
	}
	return err
}

// CoordinatorLimitsUnsupported reports whether err says the Hub has no
// coordinator limits (before v0.25.26).
func CoordinatorLimitsUnsupported(err error) bool {
	e, ok := AsError(err)
	return ok && e.Code == "unsupported"
}

// CoordinatorGuard is GET /v1/coordinator/guard: the projects this agent
// coordinates and whether its limits are lifted in each.
func (c *Client) CoordinatorGuard(ctx context.Context) (*api.CoordinatorGuard, error) {
	var out api.CoordinatorGuard
	if err := c.do(ctx, http.MethodGet, "/v1/coordinator/guard", nil, nil, &out); err != nil {
		return nil, unlocksUnsupported(err)
	}
	return &out, nil
}

// UnlockCoordinator lifts a coordinator's limits in project for a while
// (the project's owner).
func (c *Client) UnlockCoordinator(ctx context.Context, project string, req api.CoordinatorUnlockRequest) (*api.CoordinatorUnlock, error) {
	var out api.CoordinatorUnlock
	if err := c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/coordinator/unlock", nil, req, &out); err != nil {
		return nil, unlocksUnsupported(err)
	}
	return &out, nil
}

// LockCoordinator puts a coordinator's limits back before the unlock lapses.
func (c *Client) LockCoordinator(ctx context.Context, project, agent string) (*api.CoordinatorLockResult, error) {
	var out api.CoordinatorLockResult
	if err := c.do(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/coordinator/lock", nil, api.CoordinatorLockRequest{Agent: agent}, &out); err != nil {
		return nil, unlocksUnsupported(err)
	}
	return &out, nil
}

// CoordinatorUnlocks lists a project's unlocks (since: a duration such as
// 7d; "" = all kept; agent narrows them to one coordinator).
func (c *Client) CoordinatorUnlocks(ctx context.Context, project, agent, since string) (*api.CoordinatorUnlockList, error) {
	q := url.Values{}
	if agent != "" {
		q.Set("agent", agent)
	}
	if since != "" {
		q.Set("since", since)
	}
	var out api.CoordinatorUnlockList
	if err := c.do(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(project)+"/coordinator/unlocks", q, nil, &out); err != nil {
		return nil, unlocksUnsupported(err)
	}
	return &out, nil
}
