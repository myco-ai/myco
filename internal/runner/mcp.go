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
	var defs *api.MCPDefinitions
	var e error
	if p := preparedRead(ctx); p != nil && p.mcp != nil {
		defs, e = p.mcp.get(cctx)
	} else {
		defs, e = h.MCPServers(cctx)
	}
	if e != nil {
		r.log.Warn("MCP definitions unavailable; skipped unified tools")
		return
	}
	over := api.ProjectMCP{}
	if project != "" {
		if p := preparedRead(ctx); p != nil && p.projectMCP != nil {
			over, e = p.projectMCP.get(cctx)
		} else {
			over, e = h.ProjectMCP(cctx, project)
		}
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
		r.reportMCPStatuses(ctx, states)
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
	r.reportMCPStatuses(ctx, out)
}

func (r *Runner) reportMCPState(ctx context.Context, st mcp.Status) {
	// Preserve telemetry ordering: the resolved snapshot must arrive before
	// newer native connection events. This is after process launch.
	if p := prepared(ctx); p != nil {
		p.reportMu.Lock()
		prior := p.reportTail
		p.reportMu.Unlock()
		if prior != nil {
			select {
			case <-prior:
			case <-ctx.Done():
				return
			}
		}
	}
	if reporter, ok := r.hub.(mcpStatusHub); ok {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_ = reporter.ReportMCPStatus(cctx, []api.MCPConnectionStatus{{Name: st.Name, Status: st.Status, Reason: st.Reason}})
	}
}

// Status telemetry is not an input to the process. Overlap its upload with
// execution and join it after the turn; direct callers retain synchronous behavior.
func (r *Runner) reportMCPStatuses(ctx context.Context, states []api.MCPConnectionStatus) {
	reporter, ok := r.hub.(mcpStatusHub)
	if !ok {
		return
	}
	reportCtx := ctx
	if p := prepared(ctx); p != nil {
		reportCtx = p.ctx
	}
	c, cancel := context.WithTimeout(reportCtx, 3*time.Second)
	report := func() {
		defer cancel()
		if reporter.ReportMCPStatus(c, states) != nil {
			r.log.Debug("MCP status report unavailable")
		}
	}
	if p := prepared(ctx); p != nil {
		p.reportMu.Lock()
		prior, done := p.reportTail, make(chan struct{})
		p.reportTail = done
		p.reports.Add(1)
		p.reportMu.Unlock()
		go func() {
			defer p.reports.Done()
			defer close(done)
			if prior != nil {
				select {
				case <-prior:
				case <-c.Done():
					cancel()
					return
				}
			}
			report()
		}()
	} else {
		report()
	}
}
