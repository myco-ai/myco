package client

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (c *Client) AskAside(ctx context.Context, agent string, in api.AsideRequest) (*api.AsideAnswer, error) {
	var out api.AsideAnswer
	e := c.do(ctx, http.MethodPost, "/v1/agents/"+esc(agent)+"/aside", nil, in, &out)
	return &out, e
}
func (c *Client) PullAsides(ctx context.Context, runner string, wait time.Duration) ([]api.Aside, error) {
	var out api.Asides
	e := c.do(ctx, http.MethodGet, "/v1/me/asides", url.Values{"runner": {runner}, "wait": {strconv.Itoa(int(wait.Seconds()))}}, nil, &out)
	return out.Asides, e
}
func (c *Client) AsideActive(ctx context.Context, id, runner, claim string) error {
	return c.do(ctx, http.MethodGet, "/v1/me/asides/"+esc(id), url.Values{"runner": {runner}, "claim": {claim}}, nil, nil)
}
func (c *Client) AnswerAside(ctx context.Context, id string, in api.AsideResult) error {
	return c.do(ctx, http.MethodPost, "/v1/me/asides/"+esc(id), nil, in, nil)
}
