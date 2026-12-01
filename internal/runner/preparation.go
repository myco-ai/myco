package runner

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

// Turn reads overlap the acknowledgement instead of adding serial Hub RTTs.
// They remain scoped to one message: permissions, settings, and project/MCP
// changes are revalidated on every turn, never served from a stale TTL cache.
type turnRead[T any] struct {
	done  chan struct{}
	value T
	err   error
}

func startRead[T any](ctx context.Context, fn func(context.Context) (T, error)) *turnRead[T] {
	r := &turnRead[T]{done: make(chan struct{})}
	go func() { defer close(r.done); r.value, r.err = fn(ctx) }()
	return r
}
func (r *turnRead[T]) get(ctx context.Context) (T, error) {
	select {
	case <-r.done:
		return r.value, r.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

type preparationKey struct{}
type turnPreparation struct {
	ctx        context.Context
	started    time.Time
	invalid    atomic.Bool
	me         *turnRead[*api.Agent]
	project    *turnRead[*api.Project]
	super      *turnRead[*api.MeSuperagent]
	mcp        *turnRead[*api.MCPDefinitions]
	projectMCP *turnRead[api.ProjectMCP]
	reports    sync.WaitGroup
	reportMu   sync.Mutex
	reportTail chan struct{}
}

func prepared(ctx context.Context) *turnPreparation {
	p, _ := ctx.Value(preparationKey{}).(*turnPreparation)
	if p != nil && p.invalid.Load() {
		return nil
	}
	return p
}
func (r *Runner) prepareTurn(ctx context.Context, m api.Message) (context.Context, *turnPreparation) {
	p := &turnPreparation{ctx: ctx, started: time.Now()}
	if h, ok := r.hub.(meReader); ok {
		p.me = startRead(ctx, func(ctx context.Context) (*api.Agent, error) {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return h.Me(c)
		})
	}
	if h, ok := r.hub.(ProjectReader); ok && m.Project != "" {
		p.project = startRead(ctx, func(ctx context.Context) (*api.Project, error) { return h.GetProject(ctx, m.Project, false) })
	}
	if h, ok := r.hub.(SuperagentReader); ok {
		r.mu.Lock()
		fresh := time.Since(r.superAt) < time.Minute
		r.mu.Unlock()
		if !fresh {
			p.super = startRead(ctx, h.MeSuperagent)
		}
	}
	if h, ok := r.hub.(mcpHub); ok {
		p.mcp = startRead(ctx, h.MCPServers)
		if m.Project != "" {
			p.projectMCP = startRead(ctx, func(ctx context.Context) (api.ProjectMCP, error) { return h.ProjectMCP(ctx, m.Project) })
		}
	}
	return context.WithValue(ctx, preparationKey{}, p), p
}

// A thread or slot waiter must reread settings after admission; its speculative
// snapshot may predate changes made while it was queued.
func invalidatePreparation(ctx context.Context) {
	if p := prepared(ctx); p != nil {
		p.invalid.Store(true)
	}
}

type projectSectionCache struct{ version, text string }

func waitRead[T any](r *turnRead[T]) {
	if r != nil {
		<-r.done
	}
}
func (p *turnPreparation) waitReads() {
	waitRead(p.me)
	waitRead(p.project)
	waitRead(p.super)
	waitRead(p.mcp)
	waitRead(p.projectMCP)
}

// Ack retries and an unusually slow admission must not turn speculative reads
// into long-lived settings. Ordinary RTTs still overlap a single Ack.
func (p *turnPreparation) refreshAtAdmission() bool {
	return p.invalid.Load() || time.Since(p.started) > time.Second
}

// Settings and tool/project reads are consumed only while their speculative
// snapshot is fresh. Slow attachment/provider work can outlive admission.
func preparedRead(ctx context.Context) *turnPreparation {
	p := prepared(ctx)
	if p != nil && p.refreshAtAdmission() {
		return nil
	}
	return p
}
