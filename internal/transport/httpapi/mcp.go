package httpapi

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
)

func (s *Server) SetMCP(v *app.MCPService) { s.mcp = v }
func (s *Server) mcpRoutes(m *http.ServeMux) {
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
