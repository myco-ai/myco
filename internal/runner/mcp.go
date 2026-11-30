package runner

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/agenttools"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
)

type mcpHub interface {
	MCPServers(context.Context) (*api.MCPDefinitions, error)
	ProjectMCP(context.Context, string) (api.ProjectMCP, error)
}
type mcpStatusHub interface {
	ReportMCPStatus(context.Context, []api.MCPConnectionStatus) error
}

// resolveMCP is called for every turn, including continuations. Nothing is cached
// across project changes, so disabling a project tool takes effect next turn.
func (r *Runner) resolveMCP(ctx context.Context, req *harness.Request, project string) {
	req.MCP = nil
	h, ok := r.hub.(mcpHub)
	if !ok {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	defs, e := h.MCPServers(cctx)
	if e != nil {
		r.log.Warn("MCP definitions unavailable; skipped unified tools")
		return
	}
	over := api.ProjectMCP{}
	if project != "" {
		over, e = h.ProjectMCP(cctx, project)
		if e != nil {
			r.log.Warn("project MCP definitions unavailable; skipped unified tools")
			return
		}
	}
	effective := mcp.Effective(defs.Servers, over)
	if _, supported := r.harness.(harness.UnifiedMCPSupporter); !supported {
		states := make([]api.MCPConnectionStatus, 0, len(effective))
		for _, d := range effective {
			states = append(states, api.MCPConnectionStatus{Name: d.Name, Status: "unreachable", Reason: "unsupported"})
		}
		if reporter, ok := r.hub.(mcpStatusHub); ok {
			_ = reporter.ReportMCPStatus(cctx, states)
		}
		return
	}
	home, _ := os.UserHomeDir()
	opts := agenttools.Options{Home: home, Project: req.Workdir, ClaudeConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"), CodexHome: os.Getenv("CODEX_HOME"), Env: map[string]string{}}
	for _, kv := range req.Env {
		k, v, _ := strings.Cut(kv, "=")
		opts.Env[k] = v
		switch k {
		case "CLAUDE_CONFIG_DIR":
			opts.ClaudeConfigDir = v
		case "CODEX_HOME":
			opts.CodexHome = v
		}
	}
	inv := agenttools.Scan(r.harness.Name(), opts)
	own := map[string]bool{}
	for _, s := range inv.MCP {
		own[s.Name] = true
	}
	manager := r.opts.MCP
	if manager == nil {
		manager = mcp.DefaultManager(home)
	}
	servers, statuses := manager.Resolve(cctx, r.opts.HubURL, effective, own)
	req.MCP = servers
	out := make([]api.MCPConnectionStatus, 0, len(statuses))
	for _, s := range statuses {
		out = append(out, api.MCPConnectionStatus{Name: s.Name, Status: s.Status, Reason: s.Reason})
		if s.Status != "ok" && req.OnEvent != nil {
			req.OnEvent(harness.Event{Kind: "error", Text: "MCP " + s.Name + ": " + s.Status + "; skipped. Sign in or set its key on this computer."})
		}
	}
	if reporter, ok := r.hub.(mcpStatusHub); ok {
		if reporter.ReportMCPStatus(cctx, out) != nil {
			r.log.Debug("MCP status report unavailable")
		}
	}
}

func (r *Runner) reportMCPState(ctx context.Context, st mcp.Status) {
	if reporter, ok := r.hub.(mcpStatusHub); ok {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_ = reporter.ReportMCPStatus(cctx, []api.MCPConnectionStatus{{Name: st.Name, Status: st.Status, Reason: st.Reason}})
	}
}
