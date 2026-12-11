package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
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

// newerWakeError says an older Hub lacks a wake route added later (it
// answers 404 or 405 for it).
func newerWakeError(e error, what string) error {
	if ce, ok := AsError(e); ok && (ce.Status == 405 || ce.Status == 404 && (ce.Code == "internal" || strings.Contains(ce.Message, "404 page"))) {
		ce.Code = "unsupported"
		ce.Message = "this Hub cannot " + what + " yet"
		ce.Suggestion = "ask an administrator to upgrade the Hub"
		ce.Retryable = false
	}
	return e
}

// EditWake replaces a wake's name, note, busy rule and schedule (a person
// who manages its agent; hubs after v0.24.19).
func (c *Client) EditWake(ctx context.Context, id string, in api.WakeInput, dry bool) (*api.WakeResult, error) {
	var out api.WakeResult
	e := c.do(ctx, http.MethodPut, "/v1/wakes/"+esc(id), dryQuery(dry), in, &out)
	return &out, newerWakeError(e, "edit wakeups")
}

// WakeRuns is what a wake did, newest first (hubs after v0.24.19).
func (c *Client) WakeRuns(ctx context.Context, id string, limit int) (*api.WakeRuns, error) {
	var out api.WakeRuns
	var q url.Values
	if limit > 0 {
		q = url.Values{"limit": {strconv.Itoa(limit)}}
	}
	e := c.do(ctx, http.MethodGet, "/v1/wakes/"+esc(id)+"/runs", q, nil, &out)
	return &out, newerWakeError(e, "list a wakeup's runs")
}

// WakeNote reads the calling agent's current wakeup instructions.
func (c *Client) WakeNote(ctx context.Context, id string) (*api.WakeNote, error) {
	var out api.WakeNote
	err := c.do(ctx, http.MethodGet, "/v1/wakes/"+esc(id)+"/note", nil, nil, &out)
	return &out, newerWakeError(err, "read wakeup notes")
}
