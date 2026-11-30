package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/mcp"
)

func mcpDefinition(ctx context.Context, c *client.Client, project, name string) (api.MCPDefinition, error) {
	list, e := c.MCPServers(ctx)
	if e != nil {
		return api.MCPDefinition{}, e
	}
	over := api.ProjectMCP{}
	if project != "" {
		over, e = c.ProjectMCP(ctx, project)
		if e != nil {
			return api.MCPDefinition{}, e
		}
	}
	for _, d := range list.Servers {
		if d.Name == name {
			if v, ok := over[name]; ok {
				if v.Transport != "" {
					v.Name = name
					return v, nil
				}
				d.Enabled = v.Enabled
			}
			return d, nil
		}
	}
	if d, ok := over[name]; ok && d.Transport != "" {
		d.Name = name
		return d, nil
	}
	return api.MCPDefinition{}, errorf("not_found", ExitNotFound, "MCP server not found", "add it with myco mcp add, or upgrade an old Hub")
}
func mcpControl(ctx context.Context, manager *mcp.Manager, hub string, d domain.MCPDefinition, in api.MCPMachineRequest) (*api.MCPMachineResult, error) {
	out := &api.MCPMachineResult{Name: d.Name}
	switch in.Action {
	case "login":
		if d.Auth != "oauth" {
			return nil, errors.New("MCP service needs a local key; run myco mcp login --file on the target computer")
		}
		login, e := manager.Begin(ctx, hub, d)
		if e != nil {
			return nil, e
		}
		out.Status = "needs_sign_in"
		out.FlowID = login.FlowID
		out.AuthorizationURL = login.AuthorizationURL
		out.RedirectURI = login.RedirectURI
		out.ExpiresAt = &login.ExpiresAt
	case "complete":
		if manager.CompleteFor(ctx, hub, d, in.FlowID, in.Redirect) != nil {
			return nil, mcp.ErrOAuth
		}
		out.Status = "ok"
	case "logout":
		if manager.Logout(ctx, hub, d) != nil {
			return nil, mcp.ErrStore
		}
		out.Status = "needs_sign_in"
		if d.Auth == "header" || d.Auth == "env" {
			out.Status = "needs_key"
		}
		if d.Auth == "oauth" && d.ClientSecretRequired {
			out.Status = "needs_key"
		}
		if d.Auth == "none" {
			out.Status = "ok"
		}
	case "status", "test":
		d.Enabled = nil
		servers, states := manager.Resolve(ctx, hub, []domain.MCPDefinition{d}, nil)
		out.Status = "unreachable"
		if len(states) > 0 {
			out.Status = states[0].Status
		}
		if in.Action == "test" && len(servers) > 0 {
			count, e := manager.Test(ctx, servers[0])
			if e != nil {
				out.Status = "unreachable"
			} else {
				out.ToolsCount = count
			}
		}
	default:
		return nil, errors.New("unknown MCP operation")
	}
	return out, nil
}
func localMCPManager() *mcp.Manager { home, _ := os.UserHomeDir(); return mcp.DefaultManager(home) }
func reportMCPResult(c *client.Client, out *api.MCPMachineResult) {
	if out == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.ReportMCPStatus(ctx, []api.MCPConnectionStatus{{Name: out.Name, Status: out.Status}})
}

// Private JSON for --file never goes to a Hub or the command line.
func saveMCPKey(manager *mcp.Manager, hub string, d domain.MCPDefinition, raw []byte) error {
	if d.Auth != "header" && d.Auth != "env" && d.Auth != "oauth" {
		return errors.New("MCP service does not accept a local key")
	}
	var in struct {
		Header       string            `json:"header"`
		Env          map[string]string `json:"env"`
		ClientSecret string            `json:"client_secret"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid MCP key file")
	}
	if d.Auth == "oauth" {
		if in.Header != "" || len(in.Env) != 0 {
			return errors.New("invalid MCP OAuth client file")
		}
		return manager.SetOAuthClient(hub, d, in.ClientSecret)
	}
	if in.ClientSecret != "" {
		return errors.New("invalid MCP key file")
	}
	return manager.SetKey(hub, d, in.Header, in.Env)
}
