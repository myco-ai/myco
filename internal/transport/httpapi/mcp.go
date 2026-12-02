package httpapi

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
	"time"
)

func (s *Server) SetMCP(v *app.MCPService) { s.mcp = v }
func (s *Server) mcpRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/me/mcp-status", s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		if s.mcp == nil {
			writeError(w, domain.Errf(domain.CodeNotFound, "MCP unavailable"))
			return
		}
		var req struct {
			Servers []api.MCPConnectionStatus `json:"servers"`
		}
		if !decode(w, r, &req) {
			return
		}
		if e := s.mcp.Report(r.Context(), string(a.Name), req.Servers); e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	m.HandleFunc("GET /v1/machines/{id}/mcp", s.admin(s.machineMCP))
	m.HandleFunc("POST /v1/machines/{id}/mcp", s.admin(s.machineMCP))
	for _, pattern := range []string{"GET /v1/mcp/servers", "PUT /v1/mcp/servers", "DELETE /v1/mcp/servers/{server}", "GET /v1/projects/{name}/mcp", "PUT /v1/projects/{name}/mcp"} {
		m.HandleFunc(pattern, s.projectCaller(s.mcpRequest))
	}
}
func (s *Server) mcpRequest(w http.ResponseWriter, r *http.Request, c projectCall) {
	if s.mcp == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "MCP definitions unavailable"))
		return
	}
	project := r.PathValue("name")
	if r.Method == http.MethodGet {
		defs, e := s.mcp.List(r.Context(), c.by, project)
		if e != nil {
			writeError(w, e)
			return
		}
		if project != "" {
			writeJSON(w, 200, defs)
		} else {
			writeJSON(w, 200, api.MCPDefinitions{Servers: app.SortedMCP(defs)})
		}
		return
	}
	if project != "" {
		var defs api.ProjectMCP
		if !decode(w, r, &defs) {
			return
		}
		if defs == nil {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "MCP overrides must be an object"))
			return
		}
		if e := s.mcp.Set(r.Context(), c.by, project, defs, dryRun(r)); e != nil {
			writeError(w, e)
			return
		}
		if !dryRun(r) {
			s.recordAs(r, c.by, "mcp.project", project, "")
		}
		writeJSON(w, 200, defs)
		return
	}
	var d api.MCPDefinition
	remove := r.Method == http.MethodDelete
	if remove {
		d.Name = r.PathValue("server")
	} else if !decode(w, r, &d) {
		return
	}
	defs, e := s.mcp.UpdateWorkspace(r.Context(), c.by, d, remove, dryRun(r))
	if e != nil {
		writeError(w, e)
		return
	}
	if !dryRun(r) {
		action := "mcp.put"
		if remove {
			action = "mcp.remove"
		}
		s.recordAs(r, c.by, action, d.Name, "")
	}
	writeJSON(w, 200, api.MCPDefinitions{Servers: defs})
}

func (s *Server) machineMCP(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "MCP unavailable"))
		return
	}
	if !s.machinesEnabled(w) {
		return
	}
	if !s.mayOwnMachine(w, r, r.PathValue("id"), "manage MCP on") {
		return
	}
	if r.Method == "GET" {
		states, e := s.mcp.Status(r.Context(), r.PathValue("id"))
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, api.MachineMCPStatus{Machine: r.PathValue("id"), Servers: states})
		return
	}
	// Credentials are shared on this computer: only its owner/workspace managers
	// may change them, not a project coordinator allowed to spawn there.
	if !s.isMachineOwner(w, r, r.PathValue("id"), "manage MCP credentials on") {
		return
	}
	var in api.MCPMachineRequest
	if !decode(w, r, &in) {
		return
	}
	if !domain.ValidMCPName(in.Name) {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid MCP server name"))
		return
	}
	switch in.Action {
	case "login", "complete", "logout", "test", "status":
	default:
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "unknown MCP action"))
		return
	}
	if len(in.FlowID) > 128 || len(in.Redirect) > 8192 {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid MCP callback"))
		return
	}
	if in.Project != "" {
		if e := s.seesProject(r, in.Project); e != nil {
			writeError(w, e)
			return
		}
	}
	if dryRun(r) {
		writeJSON(w, 200, map[string]any{"dry_run": true, "name": in.Name, "action": in.Action})
		return
	}

	workspace, e := s.mcp.List(r.Context(), s.actorOf(r), "")
	if e != nil {
		writeError(w, e)
		return
	}
	d, ok := workspace[in.Name]
	if in.Project != "" {
		over, e := s.mcp.List(r.Context(), s.actorOf(r), in.Project)
		if e != nil {
			writeError(w, e)
			return
		}
		if x, present := over[in.Name]; present {
			if x.Transport != "" {
				d = x
				ok = true
			} else {
				d.Enabled = x.Enabled
			}
		}
	}
	if !ok {
		writeError(w, domain.Errf(domain.CodeNotFound, "MCP definition not found"))
		return
	}
	body, _ := json.Marshal(api.SpawnRequest{CLI: api.MCPCLI, MCP: &in, MCPDefinition: &d})
	reply, e := s.machines.Spawn(r.Context(), r.PathValue("id"), body, 45*time.Second)
	if e != nil {
		writeError(w, domain.Errf(domain.CodeInvalidState, "MCP machine request unavailable"))
		return
	}
	if reply == nil {
		writeError(w, domain.Errf(domain.CodeInvalidState, "MCP machine did not answer"))
		return
	}
	var res api.SpawnResult
	if json.Unmarshal([]byte(reply.Body), &res) != nil || res.MCP == nil {
		writeError(w, domain.Errf(domain.CodeInvalidState, "MCP operation failed on target computer").WithSuggestion("check its MCP status or upgrade that runner"))
		return
	}
	if in.Action == "login" || in.Action == "logout" {
		s.record(r, "mcp."+in.Action, in.Name, "")
	}
	writeJSON(w, 200, res.MCP)
}
