package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/e2e"
)

// ForkHistory reads authorized direct-source history; unavailable old Hubs are
// not retried through a broader source-history endpoint.
func (c *Client) ForkHistory(ctx context.Context, name string, limit int, cursor string) (*api.ForkHistory, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var out api.ForkHistory
	err := c.do(ctx, http.MethodGet, "/v1/console/agents/"+url.PathEscape(name)+"/fork-history", q, nil, &out)
	if err == nil {
		c.openAll(ctx, out.Messages)
		// A local client without a sealer must not render the envelope as Markdown.
		for i := range out.Messages {
			m := &out.Messages[i]
			if e2e.IsSealed(m.Body) {
				m.E2E = true
				m.Unreadable = "this client has no keys"
				m.Body = "[encrypted message: " + m.Unreadable + "]"
			}
		}
	}
	return &out, err
}
