package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/myco-ai/myco/internal/api"
)

func (c *Client) CallConversation(ctx context.Context, id string) (*api.CallConversation, error) {
	var out api.CallConversation
	err := c.do(ctx, http.MethodGet, "/v1/console/calls/"+url.PathEscape(id)+"/context", nil, nil, &out)
	if err != nil {
		return nil, callClientError(err)
	}
	c.open(ctx, &out.Task)
	for i := range out.Messages {
		c.open(ctx, &out.Messages[i])
	}
	return &out, nil
}

// The caller supplies the already authenticated call, never a model-selected
// recipient. The Hub derives all destinations again from its connected call.
func (c *Client) RecordCallTranscript(ctx context.Context, call api.Call, entry, body string) (*api.Message, error) {
	if c.Sealer != nil {
		sealed, err := c.seal(ctx, call.Agent, "note", body, nil)
		if err != nil {
			return nil, err
		}
		body = sealed
	}
	var out api.Message
	err := c.do(ctx, http.MethodPost, "/v1/console/calls/"+url.PathEscape(call.ID)+"/transcript", nil, api.CallTranscriptRequest{EntryID: entry, Body: body}, &out)
	if err != nil {
		return nil, callClientError(err)
	}
	c.open(ctx, &out)
	return &out, nil
}
