package acp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/processwatch"
)

const idleTimeout = 2 * time.Minute

type initializeResponse struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities struct {
		LoadSession     bool `json:"loadSession"`
		MCPCapabilities struct {
			HTTP bool `json:"http"`
		} `json:"mcpCapabilities"`
		SessionCapabilities struct {
			Resume json.RawMessage `json:"resume"`
			Fork   json.RawMessage `json:"fork"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

// A process belongs to one conversation. Its launch key includes the complete
// effective environment and processwatch owner; MYCO context is never removed.
// Different conversations therefore need not wait on one another's prompts.
type transport struct {
	gate                   chan struct{}
	key, launch, sessionID string
	users                  int // protected by agent.mu
	idle                   *time.Timer
	c                      *conn
	stderr                 *tailBuffer
	init                   initializeResponse
	cancel                 context.CancelFunc
	cleanup                func()
	once                   sync.Once
	stopped                chan struct{}
}

func (t *transport) stop(force bool) {
	t.once.Do(func() {
		if force && t.cancel != nil {
			t.cancel()
		}
		if t.cleanup != nil {
			t.cleanup()
		}
		if t.cancel != nil {
			t.cancel()
		}
		close(t.stopped)
	})
}

func supportsResume(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false"
}

func (a *agent) model(req harness.Request) string {
	if req.Model != "" {
		return req.Model
	}
	return a.opts.Model
}

func (a *agent) launchKey(ctx context.Context, req harness.Request) (string, []string) {
	vars := map[string]string{}
	for _, env := range [][]string{os.Environ(), a.spec.AccessEnv[req.AccessOr(a.opts.Access)], req.Env, req.Provider.EnvList()} {
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				if runtime.GOOS == "windows" {
					k = strings.ToUpper(k)
				}
				vars[k] = v
			}
		}
	}
	env := make([]string, 0, len(vars))
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	cwd := req.Workdir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	cwd, _ = filepath.Abs(cwd)
	manager, owner := processwatch.FromContext(ctx)
	binary, _ := exec.LookPath(a.spec.Binary)
	stamp := ""
	if st, err := os.Stat(binary); err == nil {
		stamp = fmt.Sprintf("%s:%d:%d", binary, st.Size(), st.ModTime().UnixNano())
	}
	// Hash only: no credentials or private MCP configuration enter diagnostics.
	privateMCP := make([]any, 0, len(req.MCP))
	for _, server := range req.MCP {
		privateMCP = append(privateMCP, []any{server.Definition, server.Headers, server.Env})
	}
	b, _ := json.Marshal([]any{a.spec, a.args(req), cwd, env, a.model(req), req.Effort, req.AccessOr(a.opts.Access), privateMCP, req.ExtraDirs, req.MCPTools, req.Provider, stamp, owner, fmt.Sprintf("%p", manager)})
	return fmt.Sprintf("%x", sha256.Sum256(b)), env
}

func (a *agent) lockTurn(ctx context.Context, sid string) (func(), error) {
	if sid == "" {
		return func() {}, nil
	}
	a.mu.Lock()
	if a.turns == nil {
		a.turns = map[string]chan struct{}{}
	}
	g := a.turns[sid]
	if g == nil {
		g = make(chan struct{}, 1)
		g <- struct{}{}
		a.turns[sid] = g
	}
	a.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g:
		return func() { g <- struct{}{} }, nil
	}
}

func (a *agent) acquire(ctx context.Context, req harness.Request) (*transport, func(), error) {
	launch, env := a.launchKey(ctx, req)
	key := launch + "/" + req.SessionID
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, nil, errClosed
	}
	if a.transports == nil {
		a.transports = map[string]*transport{}
	}
	// A changed launch context must release the old session writer first.
	var retired, waiting []*transport
	kept := a.retiring[:0]
	for _, old := range a.retiring {
		select {
		case <-old.stopped:
			continue
		default:
		}
		kept = append(kept, old)
		if old.sessionID == req.SessionID {
			waiting = append(waiting, old)
		}
	}
	a.retiring = kept
	for k, t := range a.transports {
		if t.users == 0 && t.launch != launch && (t.sessionID == req.SessionID || t.sessionID == "") {
			delete(a.transports, k)
			if t.idle != nil {
				t.idle.Stop()
			}
			retired = append(retired, t)
			a.retiring = append(a.retiring, t)
		}
	}
	t := a.transports[key]
	if t == nil {
		t = &transport{key: key, launch: launch, gate: make(chan struct{}, 1), stopped: make(chan struct{})}
		t.gate <- struct{}{}
		a.transports[key] = t
	}
	t.users++
	if t.idle != nil {
		t.idle.Stop()
		t.idle = nil
	}
	a.mu.Unlock()
	for _, old := range retired {
		old.stop(false)
	}
	releaseRef := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		t.users--
		if t.users == 0 && a.transports[t.key] == t {
			var timer *time.Timer
			timer = time.AfterFunc(idleTimeout, func() {
				a.mu.Lock()
				if t.users != 0 || a.transports[t.key] != t || t.idle != timer {
					a.mu.Unlock()
					return
				}
				delete(a.transports, t.key)
				a.retiring = append(a.retiring, t)
				a.mu.Unlock()
				t.stop(false)
			})
			t.idle = timer
		}
	}
	select {
	case <-ctx.Done():
		releaseRef()
		return nil, nil, ctx.Err()
	case <-t.gate:
	}
	release := func() { t.gate <- struct{}{}; releaseRef() }
	select {
	case <-t.stopped:
		a.mu.Lock()
		if a.transports[t.key] == t {
			delete(a.transports, t.key)
		}
		a.mu.Unlock()
		release()
		return a.acquire(ctx, req) // no prompt was sent by this invocation
	default:
	}
	// Another simultaneous new-conversation caller may have acquired the
	// prepared slot before the first caller assigned its session ID.
	if req.SessionID == "" && t.sessionID != "" {
		release()
		return a.acquire(ctx, req)
	}
	if t.c != nil && t.c.isClosed() {
		t.stop(false)
		a.mu.Lock()
		if a.transports[t.key] == t {
			delete(a.transports, t.key)
		}
		a.mu.Unlock()
		release()
		return a.acquire(ctx, req)
	}
	if t.c == nil {
		for _, old := range waiting {
			if req.OnTiming != nil {
				req.OnTiming("acp_waiting_for_previous_process")
			}
			select {
			case <-old.stopped:
			case <-ctx.Done():
				release()
				return nil, nil, ctx.Err()
			}
		}
		harness.Startup(req, "initializing")
		procCtx, kill := context.WithCancel(context.WithoutCancel(ctx))
		a.mu.Lock()
		t.cancel = kill
		if a.closed {
			kill()
		}
		a.mu.Unlock()
		c, stderr, cleanup, err := a.startConnection(ctx, procCtx, kill, req, env)
		t.cleanup, t.c, t.stderr = cleanup, c, stderr
		if err == nil {
			startCtx, cancel := context.WithTimeout(ctx, startTimeout)
			version := a.opts.ClientVersion
			if version == "" {
				version = "dev"
			}
			err = c.call(startCtx, "initialize", map[string]any{
				"protocolVersion":    protocolVersion,
				"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false},
				"clientInfo":         map[string]string{"name": "myco", "title": "myco", "version": version},
			}, &t.init)
			cancel()
		}
		if err != nil {
			t.stop(true)
			a.mu.Lock()
			if a.transports[t.key] == t {
				delete(a.transports, t.key)
			}
			a.mu.Unlock()
			release()
			diag := ""
			if stderr != nil {
				diag = stderr.String()
			}
			return nil, nil, errors.New(a.explain(err, diag))
		}
	} else if req.OnTiming != nil {
		req.OnTiming("acp_process_reused")
	}
	return t, release, nil
}

func (a *agent) remember(t *transport, sid string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.transports, t.key)
	t.sessionID = sid
	t.key = t.launch + "/" + sid
	if !a.closed {
		a.transports[t.key] = t
	}
}

// Prepare performs transport negotiation only. Session setup and model work
// belong to Run, after the final prompt and cancellation scope are available.
func (a *agent) Prepare(ctx context.Context, req harness.Request) (err error) {
	req, scrub := harness.PrivateMCP(req)
	defer scrub(&harness.Result{}, &err)
	t, release, err := a.acquire(ctx, req)
	if err == nil {
		_ = t
		release()
	}
	return err
}

func (a *agent) Close() {
	a.mu.Lock()
	a.closed = true
	all := append([]*transport{}, a.retiring...)
	a.retiring = nil
	for _, t := range all {
		if t.cancel != nil {
			t.cancel()
		}
	}
	for k, t := range a.transports {
		delete(a.transports, k)
		if t.idle != nil {
			t.idle.Stop()
		}
		all = append(all, t)
		if t.cancel != nil {
			t.cancel()
		}
	}
	a.mu.Unlock()
	for _, t := range all {
		if t.gate != nil {
			<-t.gate
		}
		t.stop(true)
		if t.gate != nil {
			t.gate <- struct{}{}
		}
	}
}
