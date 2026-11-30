package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/myco-ai/myco/internal/api"
)

// ListMCPServers retains an old Hub's 404 so the App can offer an upgrade.
func (c *Client) ListMCPServers(ctx context.Context) (*api.MCPDefinitions, error) {
	out := api.MCPDefinitions{Servers: []api.MCPDefinition{}}
	err := c.do(ctx, http.MethodGet, "/v1/mcp/servers", nil, nil, &out)
	return &out, err
}

func (c *Client) MCPServers(ctx context.Context) (*api.MCPDefinitions, error) {
	out, err := c.ListMCPServers(ctx)
	if e, ok := AsError(err); ok && e.Status == http.StatusNotFound {
		return &api.MCPDefinitions{Servers: []api.MCPDefinition{}}, nil
	}
	return out, err
}

// GetProjectMCP retains a 404 for App callers that need to distinguish it.
func (c *Client) GetProjectMCP(ctx context.Context, project string) (api.ProjectMCP, error) {
	out := api.ProjectMCP{}
	err := c.do(ctx, http.MethodGet, "/v1/projects/"+esc(project)+"/mcp", nil, nil, &out)
	return out, err
}

func (c *Client) ProjectMCP(ctx context.Context, project string) (api.ProjectMCP, error) {
	out, err := c.GetProjectMCP(ctx, project)
	if e, ok := AsError(err); ok && e.Status == http.StatusNotFound {
		return api.ProjectMCP{}, nil
	}
	return out, err
}

func (c *Client) PutMCPServer(ctx context.Context, d api.MCPDefinition, dry bool) (*api.MCPDefinitions, error) {
	var out api.MCPDefinitions
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	err := c.do(ctx, http.MethodPut, "/v1/mcp/servers", q, d, &out)
	return &out, err
}
func (c *Client) RemoveMCPServer(ctx context.Context, name string, dry bool) error {
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	return c.do(ctx, http.MethodDelete, "/v1/mcp/servers/"+esc(name), q, nil, nil)
}
func (c *Client) PutProjectMCP(ctx context.Context, project string, defs api.ProjectMCP, dry bool) error {
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	return c.do(ctx, http.MethodPut, "/v1/projects/"+esc(project)+"/mcp", q, defs, nil)
}

func (c *Client) ReportMCPStatus(ctx context.Context, states []api.MCPConnectionStatus) error {
	e := c.do(ctx, "POST", "/v1/me/mcp-status", nil, map[string]any{"servers": states}, nil)
	if x, ok := AsError(e); ok && x.Status == 404 {
		return nil
	}
	return e
}
func (c *Client) MachineMCP(ctx context.Context, id string) (*api.MachineMCPStatus, error) {
	out := api.MachineMCPStatus{Machine: id, Servers: []api.MCPConnectionStatus{}}
	e := c.do(ctx, "GET", "/v1/machines/"+esc(id)+"/mcp", nil, nil, &out)
	if x, ok := AsError(e); ok && x.Status == 404 {
		return &out, nil
	}
	return &out, e
}
func (c *Client) MCPMachineAction(ctx context.Context, id string, in api.MCPMachineRequest, dry bool) (*api.MCPMachineResult, error) {
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	var out api.MCPMachineResult
	e := c.do(ctx, "POST", "/v1/machines/"+esc(id)+"/mcp", q, in, &out)
	return &out, e
}
