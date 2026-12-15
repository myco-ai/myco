package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/myco-ai/myco/internal/api"
)

func (c *Client) RequestCall(ctx context.Context, in api.CallRequest, dry bool) (*api.Call, error) {
	var out api.Call
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	e := c.do(ctx, http.MethodPost, "/v1/notify/call", q, in, &out)
	return &out, callClientError(e)
}
func (c *Client) Calls(ctx context.Context) (*api.CallList, error) {
	var out api.CallList
	e := c.do(ctx, http.MethodGet, "/v1/console/calls", nil, nil, &out)
	return &out, callClientError(e)
}
func (c *Client) CallPresence(ctx context.Context, available bool) (*api.CallList, error) {
	var out api.CallList
	e := c.do(ctx, http.MethodPut, "/v1/console/calls/presence", nil, api.CallPresence{Available: available}, &out)
	return &out, callClientError(e)
}
func (c *Client) CallPolicy(ctx context.Context) (*api.CallPolicy, error) {
	var out api.CallPolicy
	e := c.do(ctx, http.MethodGet, "/v1/console/call-policy", nil, nil, &out)
	return &out, callClientError(e)
}
func (c *Client) SetCallPolicy(ctx context.Context, in api.CallPolicy) (*api.CallPolicy, error) {
	var out api.CallPolicy
	e := c.do(ctx, http.MethodPut, "/v1/console/call-policy", nil, in, &out)
	return &out, callClientError(e)
}
func (c *Client) CallAction(ctx context.Context, id string, in api.CallAction) (*api.Call, error) {
	var out api.Call
	e := c.do(ctx, http.MethodPost, "/v1/console/calls/"+url.PathEscape(id)+"/action", nil, in, &out)
	return &out, callClientError(e)
}
func (c *Client) ConnectedCall(ctx context.Context, id string) (*api.Call, error) {
	var out api.Call
	e := c.do(ctx, http.MethodGet, "/v1/console/calls/"+url.PathEscape(id)+"/connected", nil, nil, &out)
	return &out, callClientError(e)
}

func callClientError(err error) error {
	if e, ok := AsError(err); ok && e.Status == 404 && (e.Code == "internal" || strings.Contains(e.Message, "404 page")) {
		e.Code = "unsupported"
		e.Message = "this Hub does not support App calls"
		e.Suggestion = "upgrade the Hub to use App calls"
		e.Retryable = false
	}
	return err
}
