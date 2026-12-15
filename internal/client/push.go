package client

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"strings"
)

func (c *Client) PushDevice(ctx context.Context) (*api.PushDeviceStatus, error) {
	var out api.PushDeviceStatus
	err := c.do(ctx, http.MethodGet, "/v1/console/push-device", nil, nil, &out)
	return &out, pushClientError(err)
}
func (c *Client) RegisterPushDevice(ctx context.Context, in api.PushDeviceRegistration) (*api.PushDeviceStatus, error) {
	var out api.PushDeviceStatus
	err := c.do(ctx, http.MethodPut, "/v1/console/push-device", nil, in, &out)
	return &out, pushClientError(err)
}
func (c *Client) RevokePushDevice(ctx context.Context) error {
	return pushClientError(c.do(ctx, http.MethodDelete, "/v1/console/push-device", nil, nil, nil))
}
func pushClientError(err error) error {
	if e, ok := AsError(err); ok && e.Status == 404 && (e.Code == "internal" || e.Code == "not_found" && strings.HasPrefix(e.Message, "no route for ") && strings.Contains(e.Message, "/v1/console/push-device")) {
		e.Code = "unsupported"
		e.Message = "this Hub does not support iOS push registration"
		e.Suggestion = "upgrade the Hub to register remote notifications"
		e.Retryable = false
	}
	return err
}
