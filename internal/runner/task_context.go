package runner

import (
	"context"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/runcontext"
)

// Called inside the thread/session locks before Prepare or Run. Process ancestry
// cannot distinguish persistent agent helpers from old background jobs, and a
// tool sandbox may hide ancestry altogether. Until a per-turn proof works across
// those boundaries, every request carries the legacy, immutable task environment.
// A harness may transfer it through a verified native per-thread channel instead
// of the root process environment. The private context-file bridge stays off.
func (r *Runner) bindTaskContext(ctx context.Context, _ string, m api.Message, req *harness.Request) (func() error, error) {
	noop := func() error { return nil }
	if err := ctx.Err(); err != nil {
		return noop, err
	}
	if req.Provider != nil {
		p := *req.Provider
		p.Env = map[string]string{}
		for k, v := range req.Provider.Env {
			if !runcontext.Reserved(k) {
				p.Env[k] = v
			}
		}
		req.Provider = &p
	}
	data := runcontext.Data{Message: m.ID, Thread: m.ThreadID, From: m.From, Type: m.Type, Project: m.Project}
	req.Env = append(req.Env, runcontext.Legacy(data)...)
	req.MCP = append([]mcp.Server{}, req.MCP...)
	for i, server := range req.MCP {
		if server.Definition.Transport != "stdio" {
			continue
		}
		clean := map[string]string{}
		for k, v := range server.Env {
			if !runcontext.Reserved(k) {
				clean[k] = v
			}
		}
		for _, kv := range runcontext.Legacy(data) {
			k, v, _ := strings.Cut(kv, "=")
			clean[k] = v
		}
		server.Env = clean
		req.MCP[i] = server
	}
	return noop, ctx.Err()
}
