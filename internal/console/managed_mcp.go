package console

import (
	"context"
	"net/http"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/mcp"
)

func (b *Backend) registerManagedMCP(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/hubs/{id}/mcp/servers", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := c.ListMCPServers(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /app/hubs/{id}/mcp/servers/{name}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		if err := c.RemoveMCPServer(r.Context(), r.PathValue("name"), false); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("PUT /app/hubs/{id}/mcp/servers", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.MCPDefinition
		if !decode(w, r, &in) {
			return
		}
		out, err := c.PutMCPServer(r.Context(), in, false)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /app/hubs/{id}/projects/{name}/mcp", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := c.GetProjectMCP(r.Context(), r.PathValue("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("PUT /app/hubs/{id}/projects/{name}/mcp", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectMCP
		if !decode(w, r, &in) {
			return
		}
		if err := c.PutProjectMCP(r.Context(), r.PathValue("name"), in, false); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, in)
	}))
	mux.HandleFunc("GET /app/hubs/{id}/machines/{machine}/mcp", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := c.MachineMCP(r.Context(), r.PathValue("machine"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /app/hubs/{id}/machines/{machine}/mcp", b.withHubTimeout(time.Minute, func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.MCPMachineRequest
		if !decode(w, r, &in) {
			return
		}
		out, err := c.MCPMachineAction(r.Context(), r.PathValue("machine"), in, false)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /app/hubs/{id}/machines/{machine}/mcp/key", b.withHubAndHubTimeout(time.Minute, b.putLocalMCPKey))
}

// localMCPMembership pins a credential write to this App's enrolled machine
// in the selected workspace. A machine name or hostname is not sufficient.
func (b *Backend) localMCPMembership(ctx context.Context, c *client.Client, hub Hub, id string) (config.MachineHub, error) {
	denied := &client.Error{Status: http.StatusForbidden, Code: "permission_denied", Message: "enter the key on the computer running the selected agent"}
	if b.Local == nil {
		return config.MachineHub{}, denied
	}
	local, err := config.LoadMachine(b.Local.configPath())
	if err != nil || local == nil {
		return config.MachineHub{}, denied
	}
	own, ok := local.For(hub.URL)
	if !ok || own.NamePrefix == "" {
		return config.MachineHub{}, denied
	}
	machines, err := c.Machines(ctx)
	if err != nil {
		return config.MachineHub{}, err
	}
	for _, machine := range machines {
		if machine.ID != id || machine.Node != own.NamePrefix+"machine" {
			continue
		}
		me, err := c.Whoami(ctx)
		if err != nil {
			return config.MachineHub{}, err
		}
		if me.Member != nil && (me.Member.ID == machine.OwnerID ||
			machine.OwnerID == "" && me.Member.Role == "owner") || me.Member == nil && me.Admin {
			return own, nil
		}
		return config.MachineHub{}, denied
	}
	return config.MachineHub{}, denied
}

func mcpDefinitionForKey(ctx context.Context, c *client.Client, name, project string) (api.MCPDefinition, error) {
	if project != "" {
		defs, err := c.GetProjectMCP(ctx, project)
		if err != nil {
			return api.MCPDefinition{}, err
		}
		if def := defs[name]; def.Transport != "" {
			return def, nil
		}
	}
	defs, err := c.ListMCPServers(ctx)
	if err != nil {
		return api.MCPDefinition{}, err
	}
	for _, def := range defs.Servers {
		if def.Name == name {
			return def, nil
		}
	}
	return api.MCPDefinition{}, &client.Error{Status: http.StatusNotFound, Code: "not_found", Message: "MCP server not found"}
}

// putLocalMCPKey is a console-only endpoint. The credentials are passed
// directly to the runner's local store.
func (b *Backend) putLocalMCPKey(w http.ResponseWriter, r *http.Request, c *client.Client, hub Hub) {
	var in struct {
		Name         string            `json:"name"`
		Project      string            `json:"project"`
		HeaderValue  string            `json:"header_value"`
		EnvValues    map[string]string `json:"env_values"`
		ClientSecret *string           `json:"client_secret"`
	}
	own, err := b.localMCPMembership(r.Context(), c, hub, r.PathValue("machine"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if !decode(w, r, &in) {
		return
	}
	def, err := mcpDefinitionForKey(r.Context(), c, in.Name, in.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	manager := mcp.DefaultManager(b.Local.Home)
	switch {
	case in.ClientSecret == nil:
		err = manager.SetKey(own.Hub, def, in.HeaderValue, in.EnvValues)
	case def.Auth == "oauth" && in.HeaderValue == "" && len(in.EnvValues) == 0:
		err = manager.SetOAuthClient(own.Hub, def, *in.ClientSecret)
	default:
		err = mcp.ErrStore
	}
	if err != nil {
		writeErr(w, &client.Error{Status: http.StatusConflict, Code: "mcp_key_failed", Message: "could not store this MCP key on this computer"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
