package client

import (
	"context"
	"net/http"
	"strings"

	"github.com/myco-ai/myco/internal/api"
)

func attentionRouteError(err error) error {
	if e, ok := AsError(err); ok && ((e.Status == 404 && (e.Code != "not_found" || strings.HasPrefix(e.Message, "no route for "))) || e.Status == 405) {
		return &Error{Status: 501, Code: "unsupported", Message: "this Hub does not provide this task attention operation", Suggestion: "upgrade the workspace Hub"}
	}
	return err
}

// AnswerQuestion only uses the dedicated route: never fall back to an unbound steer.
func (c *Client) AnswerQuestion(ctx context.Context, task string, in api.QuestionAnswerRequest) (*api.Message, error) {
	body, err := c.sealAbout(ctx, task, true, "steer", in.Body, in.Attachments)
	if err != nil {
		return nil, err
	}
	in.Body = body
	var out api.Message
	if err := c.do(ctx, http.MethodPost, "/v1/console/messages/"+esc(task)+"/answer", nil, in, &out); err != nil {
		return nil, attentionRouteError(err)
	}
	c.open(ctx, &out)
	return &out, nil
}

// Approval reads one authorized approval, including records outside the list window.
func (c *Client) Approval(ctx context.Context, id string) (*api.Approval, error) {
	var out api.Approval
	if err := c.do(ctx, http.MethodGet, "/v1/console/approvals/"+esc(id), nil, nil, &out); err != nil {
		return nil, attentionRouteError(err)
	}
	return &out, nil
}
