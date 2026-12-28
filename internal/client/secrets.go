package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/myco-ai/myco/internal/api"
)

// Secrets (hubs from v0.25.17). No call sends or receives a value in the
// clear: values travel sealed for the agent's receiving key.

// PutSecretKey publishes the agent's secret receiving key.
func (c *Client) PutSecretKey(ctx context.Context, k api.SecretKey) (*api.SecretKey, error) {
	var out api.SecretKey
	if err := c.do(ctx, http.MethodPut, "/v1/me/secret-key", nil, k, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// allSecrets asks for the secrets of the agent's projects too (an older
// hub, without them, ignores it).
var allSecrets = url.Values{"scope": {"all"}}

func dryAll(dry bool) url.Values {
	q := url.Values{"scope": {"all"}}
	for k, v := range dryQuery(dry) {
		q[k] = v
	}
	return q
}

// Secrets lists the agent's secrets, and those of its projects.
func (c *Client) Secrets(ctx context.Context) ([]api.Secret, error) {
	var out api.SecretList
	if err := c.do(ctx, http.MethodGet, "/v1/me/secrets", allSecrets, nil, &out); err != nil {
		return nil, err
	}
	return out.Secrets, nil
}

// Secret returns one of the agent's secrets, or of its projects' ("NAME",
// or "project/NAME").
func (c *Client) Secret(ctx context.Context, name string) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodGet, "/v1/me/secrets/"+esc(name), allSecrets, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RequestSecret asks the agent's owner to enter a secret for this agent. One
// a project of the agent's has already is answered instead (Project is
// set, nobody is asked), unless own.
func (c *Client) RequestSecret(ctx context.Context, req api.SecretRequest, own, dry bool) (*api.Secret, error) {
	q := dryAll(dry)
	if own {
		q = dryQuery(dry)
	}
	var out api.Secret
	if err := c.do(ctx, http.MethodPost, "/v1/me/secrets/requests", q, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RequestProjectSecret asks a project's owner to enter a secret for all of
// its agents.
func (c *Client) RequestProjectSecret(ctx context.Context, req api.ProjectSecretRequest, dry bool) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodPost, "/v1/me/project-secrets/requests", dryQuery(dry), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RegisterSecret records a value entered on this computer.
func (c *Client) RegisterSecret(ctx context.Context, req api.SecretRegister, dry bool) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodPost, "/v1/me/secrets", dryQuery(dry), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UseSecrets asks whether secrets may be used with a command now.
func (c *Client) UseSecrets(ctx context.Context, req api.SecretUse) (*api.SecretUseResult, error) {
	var out api.SecretUseResult
	if err := c.do(ctx, http.MethodPost, "/v1/me/secrets/use", allSecrets, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeSecret revokes one of the agent's secrets.
func (c *Client) RevokeSecret(ctx context.Context, name string, dry bool) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodDelete, "/v1/me/secrets/"+esc(name), dryQuery(dry), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SecretDeliveries lists sealed values waiting for this computer, and
// project secrets it must delete.
func (c *Client) SecretDeliveries(ctx context.Context) (*api.SecretDeliveryList, error) {
	var out api.SecretDeliveryList
	if err := c.do(ctx, http.MethodGet, "/v1/me/secret-deliveries", allSecrets, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AckSecret tells the hub this computer stored version; it drops the
// sealed value.
func (c *Client) AckSecret(ctx context.Context, secretID string, version int) error {
	return c.do(ctx, http.MethodPost, "/v1/me/secret-deliveries/"+esc(secretID)+"/ack", nil, api.SecretAck{Version: version}, nil)
}

// OwnedSecrets lists the secrets the signed-in member owns.
func (c *Client) OwnedSecrets(ctx context.Context) ([]api.Secret, error) {
	var out api.SecretList
	if err := c.do(ctx, http.MethodGet, "/v1/console/secrets", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Secrets, nil
}

// OwnedSecret returns a secret the member owns, with the agent's receiving
// key to seal a value for.
func (c *Client) OwnedSecret(ctx context.Context, id string) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodGet, "/v1/console/secrets/"+esc(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeOwnedSecret revokes a secret the member owns.
func (c *Client) RevokeOwnedSecret(ctx context.Context, id string) (*api.Secret, error) {
	var out api.Secret
	if err := c.do(ctx, http.MethodDelete, "/v1/console/secrets/"+esc(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ApproveWith approves a typed approval with its kind's body (a sealed
// secret value, a command's scope).
func (c *Client) ApproveWith(ctx context.Context, approvalID string, body any) (*api.Approval, error) {
	var out api.Approval
	if err := c.do(ctx, http.MethodPost, "/v1/console/approvals/"+esc(approvalID)+"/approve", nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
