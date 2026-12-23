package client

import (
	"context"
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/e2e"
)

// Project secrets, for the project's owner on one of their devices. Values
// are sealed here; the hub gets the sealed form only.

func projectSecretPath(project, name string) string {
	return "/v1/projects/" + esc(project) + "/secrets/" + esc(name)
}

// ProjectSecrets lists a project's secrets and the agents they can be
// sealed for.
func (c *Client) ProjectSecrets(ctx context.Context, project string) (*api.ProjectSecretList, error) {
	var out api.ProjectSecretList
	if err := c.do(ctx, http.MethodGet, "/v1/projects/"+esc(project)+"/secrets", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PutProjectSecret stores a new sealed value.
func (c *Client) PutProjectSecret(ctx context.Context, project, name string, in api.ProjectSecretValue) (*api.ProjectSecret, error) {
	var out api.ProjectSecret
	if err := c.do(ctx, http.MethodPut, projectSecretPath(project, name), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EditProjectSecret changes the commands it may be used with.
func (c *Client) EditProjectSecret(ctx context.Context, project, name string, in api.ProjectSecretEdit) (*api.ProjectSecret, error) {
	var out api.ProjectSecret
	if err := c.do(ctx, http.MethodPatch, projectSecretPath(project, name), nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeProjectSecret ends a project secret for every agent.
func (c *Client) RevokeProjectSecret(ctx context.Context, project, name string) (*api.ProjectSecret, error) {
	var out api.ProjectSecret
	if err := c.do(ctx, http.MethodDelete, projectSecretPath(project, name), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendProjectSecret adds agents' copies of the current value.
func (c *Client) SendProjectSecret(ctx context.Context, project, name string, in api.ProjectSecretCopies) (*api.ProjectSecret, error) {
	var out api.ProjectSecret
	if err := c.do(ctx, http.MethodPost, projectSecretPath(project, name)+"/copies", nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProjectSecretSends lists the values this member's App should seal again.
func (c *Client) ProjectSecretSends(ctx context.Context) ([]api.ProjectSecretSend, error) {
	var out api.ProjectSecretSends
	if err := c.do(ctx, http.MethodGet, "/v1/console/project-secret-sends", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Sends, nil
}

// SealProjectSecret seals a project secret's value for all of the member's
// own devices, signed by this one (whether or not the workspace encrypts
// messages: a secret is always sealed).
func (c *Client) SealProjectSecret(ctx context.Context, owner, project, secretID string, version int, value []byte) (string, error) {
	devices, err := c.devicesOf(ctx, false)
	if err != nil {
		return "", err
	}
	var readers []string
	for _, d := range devices {
		readers = append(readers, d.EncKey)
	}
	return e2e.Seal(c.Sealer.ID, e2e.ProjectSecretHeader(owner, project, secretID, version), value, readers)
}

// OpenProjectSecret opens the member's own copy, checking that one of their
// devices sealed it for this secret and version.
func (c *Client) OpenProjectSecret(ctx context.Context, s api.ProjectSecret) ([]byte, error) {
	devices, err := c.devicesOf(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		if d.SignKey == s.SignKey {
			return e2e.Open(c.Sealer.ID, e2e.ProjectSecretHeader(s.OwnerID, s.ProjectID, s.ID, s.Version), s.Sealed, d.SignKey)
		}
	}
	return nil, e2e.ErrUnknownSigner
}
