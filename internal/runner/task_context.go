package runner

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/runcontext"
)

// Called only inside the thread/session locks, with final provider/env/model
// settings. Those locks remain held until the turn's context is invalidated.
func (r *Runner) bindTaskContext(ctx context.Context, key string, m api.Message, req *harness.Request) (func() error, error) {
	noop := func() error { return nil }
	if err := ctx.Err(); err != nil {
		return noop, err
	}
	// Protect routing metadata even on the legacy cold path.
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
	if _, ok := r.harness.(harness.Preparer); !runcontext.OriginSupported || !ok || r.opts.StatePath == "" || runcontext.EnvValue(req.Env, "MYCO_BIN") == "" {
		return noop, nil
	}
	r.mu.Lock()
	if r.contextDisabled {
		r.mu.Unlock()
		return noop, nil
	}
	s := r.contextStore
	if s == nil {
		var err error
		s, err = runcontext.New(r.opts.StatePath, r.opts.HubURL, r.opts.ProcessWorkspace, r.opts.ProcessMember, r.opts.Self, runcontext.EnvValue(req.Env, "MYCO_CONFIG"))
		if err != nil {
			r.mu.Unlock()
			return noop, nil
		} // safe legacy cold launch
		r.contextStore = s
	}
	r.mu.Unlock()
	effective := append(append([]string{}, os.Environ()...), req.Env...)
	if req.Provider != nil {
		effective = append(effective, req.Provider.EnvList()...)
	}
	effective = append(effective, "MYCO_BIN="+runcontext.EnvValue(req.Env, "MYCO_BIN"))
	cli, ok := s.CLI(ctx, effective)
	if err := ctx.Err(); err != nil {
		return noop, err
	}
	if !ok {
		return noop, nil
	}
	t, err := s.Publish(ctx, key, runcontext.Data{Message: m.ID, Thread: m.ThreadID, From: m.From, Type: m.Type, Project: m.Project}, runcontext.EnvValue(req.Env, "MYCO_BIN"))
	if err != nil {
		return noop, errors.New("cannot publish the current runner task context; no turn was dispatched")
	}
	// Providers must never override routing metadata or the pinned CLI. Other
	// environment values, secrets and launch settings remain exactly as resolved.
	if req.Provider != nil {
		p := *req.Provider
		p.Env = map[string]string{}
		for k, v := range req.Provider.Env {
			if !runcontext.Reserved(k) && !strings.EqualFold(k, "PATH") && !strings.EqualFold(k, "MYCO_BIN") {
				p.Env[k] = v
			}
		}
		req.Provider = &p
	}
	cleaned := make([]string, 0, len(req.Env))
	for _, kv := range req.Env {
		k, _, _ := strings.Cut(kv, "=")
		if !runcontext.Reserved(k) {
			cleaned = append(cleaned, kv)
		}
	}
	req.Env = append(cleaned, t.Environment()...)
	req.Env = append(req.Env, runcontext.PinnedEnvironment(cli, effective)...)
	req.MCP = append([]mcp.Server{}, req.MCP...)
	for i, server := range req.MCP {
		if server.Definition.Transport != "stdio" {
			continue
		}
		clean := map[string]string{}
		for k, v := range server.Env {
			if !runcontext.Reserved(k) && !strings.EqualFold(k, "PATH") && !strings.EqualFold(k, "MYCO_BIN") {
				clean[k] = v
			}
		}
		for _, kv := range append(t.Environment(), runcontext.PinnedEnvironment(cli, effective)...) {
			k, v, _ := strings.Cut(kv, "=")
			clean[k] = v
		}
		server.Env = clean
		req.MCP[i] = server
	}
	if err := ctx.Err(); err != nil {
		_ = t.End()
		return noop, err
	}
	return t.End, nil
}
