package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/processwatch"
)

var errLiveClosed = errors.New("claude harness closed")

type liveGate struct {
	token chan struct{}
	users int
}

var errLiveUnavailable = errors.New("claude streaming input unavailable")

const liveStartTimeout = 12 * time.Second
const liveStopTimeout = 7 * time.Second
const livePipeGrace = 250 * time.Millisecond

type liveLine struct {
	data       []byte
	beforeTurn bool
}

type liveConfig struct {
	key, slot  string
	env        []string
	executable os.FileInfo
}
type liveProcess struct {
	key, slot      string
	stdin          io.WriteCloser
	lines          chan liveLine
	done, exited   chan struct{}
	processDone    chan struct{}
	cancel         context.CancelFunc
	writeMu        sync.Mutex
	once           sync.Once
	idle           *time.Timer
	idleGeneration uint64
	users          int // protected by claude.mu
	dispatched     atomic.Bool
	tainted        atomic.Bool
	cost           *float64
	executable     os.FileInfo
}

// The complete immutable task environment is a process boundary. A transport
// may only move from Prepare to Run for that same invocation, never to a later
// message: the CLI can start its own turns without receiving user input.
func (c *claude) liveConfig(ctx context.Context, req harness.Request) (liveConfig, error) {
	cfg := liveConfig{}
	env := map[string]string{}
	unset := map[string]bool{}
	for _, k := range inheritedSessionEnv(os.Environ()) {
		k = liveEnvKey(k)
		unset[k] = true
	}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		k = liveEnvKey(k)
		if ok && !unset[k] {
			env[k] = v
		}
	}
	for _, kv := range req.Env {
		k, v, ok := strings.Cut(kv, "=")
		k = liveEnvKey(k)
		if ok {
			env[k] = v
		}
	}
	// No context indirection: Bash children inherit immutable real task values.
	for _, k := range []string{"MYCO_RUN_CONTEXT", "MYCO_RUN_CONTEXT_BINDING"} {
		env[k] = ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cfg.env = append(cfg.env, k+"="+env[k])
	}
	dir := req.Workdir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return cfg, err
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return cfg, err
	}
	binary := c.opts.Binary
	if p, err := exec.LookPath(binary); err == nil {
		binary = p
	}
	if p, err := filepath.EvalSymlinks(binary); err == nil {
		binary = p
	}
	manager, owner := processwatch.FromContext(ctx)
	// JSON tags deliberately hide credentials. Include private values explicitly
	// in the in-memory hash, never in logs, error messages, or persisted metadata.
	private := []any{}
	for _, s := range req.MCP {
		private = append(private, []any{s.Definition, s.Headers, s.Env})
	}
	var provider any
	if req.Provider != nil {
		provider = []any{req.Provider.Model, req.Provider.Env, req.Provider.ConfigArgs}
	}
	var guard any
	if req.RoleGuard != nil {
		// The hook asks the hub itself: an unlock needs no new process.
		guard = []any{req.RoleGuard.Project, req.RoleGuard.Hook}
	}
	data, err := json.Marshal([]any{binary, dir, c.opts.Args, firstOf(req.Model, c.opts.Model), req.Effort, req.AccessOr(c.opts.Access), req.NativeApprovalPolicy, req.MCPTools, req.ExtraDirs, cfg.env, provider, private, owner, fmt.Sprintf("%p", manager), guard})
	if err != nil {
		return cfg, err
	}
	sum := sha256.New()
	_, _ = sum.Write(data)
	fingerprint := func(path string) {
		b, e := os.ReadFile(path)
		fmt.Fprintf(sum, "%s:%t:", path, e == nil)
		if e == nil {
			_, _ = sum.Write(b)
		}
	}
	if st, e := os.Stat(binary); e == nil {
		cfg.executable = st
		fmt.Fprintf(sum, "%d:%d", st.Size(), st.ModTime().UnixNano())
	}
	home := env["CLAUDE_CONFIG_DIR"]
	if home == "" {
		userHome := env["HOME"]
		if userHome == "" {
			userHome = env["USERPROFILE"]
		}
		if userHome == "" {
			userHome, _ = os.UserHomeDir()
		}
		home = filepath.Join(userHome, ".claude")
	}
	fingerprint(filepath.Join(home, "settings.json"))
	fingerprint(filepath.Join(home, ".credentials.json"))
	for _, path := range liveCredentialFiles(env) {
		st, e := os.Stat(path)
		fmt.Fprintf(sum, "credential-generation:%s:%t:", path, e == nil)
		if e == nil {
			fmt.Fprintf(sum, "%d:%d:", st.Size(), st.ModTime().UnixNano())
		}
	}
	fingerprint(filepath.Join(home, "managed-settings.json"))
	// Device policies are launch configuration as well as user/project files.
	policyDir := livePolicyDir(env)
	for _, name := range []string{"managed-settings.json", "managed-mcp.json"} {
		fingerprint(filepath.Join(policyDir, name))
	}
	dropins, _ := filepath.Glob(filepath.Join(policyDir, "managed-settings.d", "*.json"))
	for _, path := range dropins {
		fingerprint(path)
	}

	// Only configuration fields: the CLI rewrites unrelated UI/session counters.
	global := filepath.Join(home, ".claude.json")
	if env["CLAUDE_CONFIG_DIR"] == "" {
		global = filepath.Join(filepath.Dir(home), ".claude.json")
	}
	if b, e := os.ReadFile(global); e == nil {
		var doc map[string]json.RawMessage
		if json.Unmarshal(b, &doc) == nil {
			settings := map[string]json.RawMessage{"mcpServers": doc["mcpServers"], "oauthAccount": doc["oauthAccount"]}
			var projects map[string]map[string]json.RawMessage
			_ = json.Unmarshal(doc["projects"], &projects)
			for _, key := range []string{"mcpServers", "enabledMcpjsonServers", "disabledMcpjsonServers", "enableAllProjectMcpServers", "disabledMcpServers", "allowedTools", "hasTrustDialogAccepted"} {
				settings["project:"+key] = projects[dir][key]
			}
			b, _ = json.Marshal(settings)
			_, _ = sum.Write(b)
		} else {
			_, _ = sum.Write(b)
		}
	}
	for path := dir; path != ""; {
		for _, name := range []string{".claude/settings.json", ".claude/settings.local.json", ".mcp.json"} {
			fingerprint(filepath.Join(path, name))
		}
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
	}
	cfg.key = hex.EncodeToString(sum.Sum(nil))
	cfg.slot = req.SessionID
	if cfg.slot == "" {
		cfg.slot = "new:" + cfg.key
	}
	return cfg, nil
}

// Callers hold the session gate, never the pool lock while starting or reaping.
func (c *claude) acquireLive(ctx context.Context, req harness.Request, cfg liveConfig) (*liveProcess, func(), error) {
	var err error
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, func() {}, errLiveClosed
	}
	p := c.live[cfg.slot]
	tainted := p != nil && p.tainted.Load()
	reused := p != nil && p.key == cfg.key && p.executable != nil && cfg.executable != nil && os.SameFile(p.executable, cfg.executable) && !p.dispatched.Load() && !p.tainted.Load()
	if p != nil {
		if p.idle != nil {
			p.idle.Stop()
			p.idle = nil
			p.idleGeneration++
		}
		select {
		case <-p.done:
			reused = false
		default:
		}
	}
	// Never share a still-leased writer.
	if p != nil && p.users != 0 {
		c.mu.Unlock()
		return nil, func() {}, harness.ErrSessionBusy
	}
	if reused {
		p.users++
	}
	c.mu.Unlock()
	if !reused {
		if p != nil {
			if !p.stop() {
				return nil, func() {}, harness.ErrSessionBusy
			}
			c.mu.Lock()
			if c.live[cfg.slot] == p {
				delete(c.live, cfg.slot)
			}
			c.mu.Unlock()
		}
		if tainted {
			return nil, func() {}, errLiveUnavailable
		}
		p, err = c.startLive(ctx, req, cfg)
		if err != nil {
			return nil, func() {}, err
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			p.stop()
			return nil, func() {}, errLiveClosed
		}
		c.live[cfg.slot] = p
		p.users++
		c.evictIdleLocked(p)
		c.mu.Unlock()
	}
	release := sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		p.users--
		if p.users == 0 && c.live[p.slot] == p {
			p.idleGeneration++
			generation := p.idleGeneration
			c.evictIdleLocked(p)
			p.idle = time.AfterFunc(c.idleTimeout, func() {
				c.mu.Lock()
				if c.live[p.slot] != p || p.users != 0 || p.idleGeneration != generation {
					c.mu.Unlock()
					return
				}
				p.close() // mark retiring before a new lease can be acquired
				c.mu.Unlock()
				c.dropLive(p)
			})
		}
	})
	if reused && req.OnTiming != nil {
		req.OnTiming("claude_process_reused")
	}
	return p, release, nil
}

// Caller holds c.mu. At most one unused preparation is retained per runner;
// active leases and retiring process fences remain untouched.
func (c *claude) evictIdleLocked(keep *liveProcess) {
	for _, other := range c.live {
		if other == keep || other.users != 0 {
			continue
		}
		select {
		case <-other.done:
			continue
		default:
		}
		other.close()
		go c.dropLive(other)
	}
}

func (c *claude) sessionGate(ctx context.Context, slot string) (func(), error) {
	c.mu.Lock()
	g := c.gates[slot]
	if g == nil {
		g = &liveGate{token: make(chan struct{}, 1)}
		g.token <- struct{}{}
		c.gates[slot] = g
	}
	g.users++
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		g.users--
		if g.users == 0 {
			delete(c.gates, slot)
		}
	}
	select {
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	case <-g.token:
	}
	return func() { g.token <- struct{}{}; drop() }, nil
}

func (c *claude) startLive(parent context.Context, req harness.Request, cfg liveConfig) (*liveProcess, error) {
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	proc, clean, err := c.process(req, true)
	if err != nil {
		return nil, err
	}
	proc.Env = cfg.env
	proc.CleanEnv = true
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	stopLifetime := context.AfterFunc(c.lifetime, cancel)
	cleanup := clean
	clean = func() { stopLifetime(); cleanup() }
	p := &liveProcess{key: cfg.key, slot: cfg.slot, lines: make(chan liveLine, 128), done: make(chan struct{}), exited: make(chan struct{}), cancel: cancel, cost: sessionCost(req), executable: cfg.executable}
	cmd := harness.Command(ctx, proc)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		clean()
		return nil, errLiveUnavailable
	}
	p.stdin = stdin
	// Own the read ends instead of StdoutPipe/StderrPipe: Wait must reap
	// the root independently of EOF on descriptors inherited by descendants.
	stdout, stdoutChild, err := os.Pipe()
	if err != nil {
		stdin.Close()
		cancel()
		clean()
		return nil, errLiveUnavailable
	}
	stderr, stderrChild, err := os.Pipe()
	if err != nil {
		stdin.Close()
		stdout.Close()
		stdoutChild.Close()
		cancel()
		clean()
		return nil, errLiveUnavailable
	}
	cmd.Stdout = stdoutChild
	cmd.Stderr = stderrChild
	if err = cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		stdoutChild.Close()
		stderr.Close()
		stderrChild.Close()
		cancel()
		clean()
		return nil, errLiveUnavailable
	}
	_ = stdoutChild.Close()
	_ = stderrChild.Close()
	if req.OnTiming != nil {
		req.OnTiming("process_started")
	}
	stderrDone := make(chan struct{})
	stdoutDone := make(chan struct{})
	processDone := make(chan struct{})
	p.processDone = processDone
	go func() { defer close(stderrDone); _, _ = io.Copy(io.Discard, stderr) }()
	go func() {
		defer close(stdoutDone)
		defer close(p.lines)
		defer p.close()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 32<<20)
		for sc.Scan() {
			line := liveLine{data: append([]byte(nil), sc.Bytes()...), beforeTurn: !p.dispatched.Load()}
			var meta struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(line.data, &meta)
			if line.beforeTurn {
				// Initialization control replies are needed by Prepare. Hooks, system
				// notices and model-shaped output before dispatch belong to no turn.
				if meta.Type != "control_response" {
					p.tainted.Store(true)
					p.close()
					return
				}
			}
			select {
			case p.lines <- line:
			case <-p.done:
				return
			}
		}
	}()
	go func() { _ = cmd.Wait(); close(processDone) }()
	go func() {
		// A daemon can outlive both the root and its process group while holding
		// either pipe. Bound reader lifetime after close OR root exit, then reap.
		select {
		case <-p.done:
		case <-processDone:
		}
		timer := time.AfterFunc(livePipeGrace, func() { _ = stdout.Close(); _ = stderr.Close() })
		<-stdoutDone
		<-stderrDone
		timer.Stop()
		_ = stdout.Close()
		_ = stderr.Close()
		<-processDone
		clean()
		close(p.exited)
	}()
	initCtx, stop := context.WithTimeout(parent, liveStartTimeout)
	defer stop()
	_, err = p.send(initCtx, map[string]any{"type": "control_request", "request_id": "myco-init", "request": map[string]any{"subtype": "initialize"}})
	if err == nil {
		for err == nil {
			select {
			case <-initCtx.Done():
				err = initCtx.Err()
			case line, ok := <-p.lines:
				if !ok {
					err = errLiveUnavailable
					break
				}
				var response struct {
					Type     string `json:"type"`
					Response struct {
						Subtype   string `json:"subtype"`
						RequestID string `json:"request_id"`
					} `json:"response"`
				}
				if json.Unmarshal(line.data, &response) == nil && response.Type == "control_response" && response.Response.RequestID == "myco-init" {
					if response.Response.Subtype != "success" {
						err = errLiveUnavailable
						break
					}
					if req.OnTiming != nil {
						req.OnTiming("first_cli_event")
					}
					return p, nil
				}
			}
		}
	}
	if !p.stop() {
		c.mu.Lock()
		if !c.closed {
			c.live[cfg.slot] = p
		}
		c.mu.Unlock()
		return nil, harness.ErrSessionBusy
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	return nil, errLiveUnavailable
}

func (p *liveProcess) close() { p.once.Do(func() { close(p.done); p.cancel(); _ = p.stdin.Close() }) }
func (p *liveProcess) stop() bool {
	p.close()
	timer := time.NewTimer(liveStopTimeout)
	defer timer.Stop()
	select {
	case <-p.exited:
		return true
	case <-timer.C:
		return false
	}
}
func (p *liveProcess) send(ctx context.Context, v any) (int, error) {
	return p.writeLine(ctx, v, false)
}
func (p *liveProcess) sendTurn(ctx context.Context, v any) (int, error) {
	return p.writeLine(ctx, v, true)
}
func (p *liveProcess) writeLine(ctx context.Context, v any, dispatch bool) (int, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	b = append(b, '\n')
	type written struct {
		n   int
		err error
	}
	done := make(chan written, 1)
	go func() {
		// Arm at the write attempt, after serialization. Responses can arrive
		// before Write returns; pre-turn lines keep their receipt-time tag.
		if dispatch {
			p.dispatched.Store(true)
		}
		p.writeMu.Lock()
		defer p.writeMu.Unlock()
		n, e := p.stdin.Write(b)
		if e == nil && n != len(b) {
			e = io.ErrShortWrite
		}
		done <- written{n, e}
	}()
	select {
	case w := <-done:
		return w.n, w.err
	case <-ctx.Done():
		p.stop()
		return 1, ctx.Err()
	}
}

// Keep an unresponsive session writer in the pool as retiring until reaped.
// A later turn must not race it by opening a replacement or one-shot process.
func (c *claude) dropLive(p *liveProcess) bool {
	c.mu.Lock()
	if p.idle != nil {
		p.idle.Stop()
	}
	c.mu.Unlock()
	if !p.stop() {
		return false
	}
	c.mu.Lock()
	if c.live[p.slot] == p {
		delete(c.live, p.slot)
	}
	c.mu.Unlock()
	return true
}

// Prepare initializes the CLI without sending a user message or starting a turn.
// Only unused preparation is cached; every dispatched invocation is reaped.
func (c *claude) Prepare(ctx context.Context, req harness.Request) error {
	if req.Fork || len(c.opts.Args) > 0 {
		return nil
	}
	cfg, err := c.liveConfig(ctx, req)
	if err != nil {
		return err
	}
	unlock, err := c.sessionGate(ctx, cfg.slot)
	if err != nil {
		return err
	}
	defer unlock()
	_, release, err := c.acquireLive(ctx, req, cfg)
	defer release()
	return err
}
func (c *claude) Close() {
	c.cancel()
	c.mu.Lock()
	c.closed = true
	all := make([]*liveProcess, 0, len(c.live))
	for key, p := range c.live {
		delete(c.live, key)
		if p.idle != nil {
			p.idle.Stop()
		}
		all = append(all, p)
	}
	c.mu.Unlock()
	for _, p := range all {
		p.close()
	}
	timer := time.NewTimer(liveStopTimeout)
	defer timer.Stop()
	for _, p := range all {
		select {
		case <-p.exited:
		case <-timer.C:
			return
		}
	}
}

func (c *claude) runLive(ctx context.Context, req harness.Request) (harness.Result, bool, error) {
	cfg, err := c.liveConfig(ctx, req)
	if err != nil {
		return harness.Result{}, false, err
	}
	// Keep generations of the same session from writing concurrently. A waiter
	// never falls back to an overlapping one-shot process.
	unlock, err := c.sessionGate(ctx, cfg.slot)
	if err != nil {
		return harness.Result{}, false, err
	}
	defer unlock()
	p, release, err := c.acquireLive(ctx, req, cfg)
	if err != nil {
		return harness.Result{}, false, err
	}
	defer release()
	completed := false
	defer func() {
		if completed {
			_ = p.stdin.Close()
			grace := time.NewTimer(livePipeGrace)
			select {
			case <-p.processDone:
			case <-p.done:
			case <-grace.C:
			}
			grace.Stop()
		}
		c.dropLive(p)
	}()
	if p.tainted.Load() {
		return harness.Result{}, false, errLiveUnavailable
	}
	select {
	case <-p.done:
		if !c.dropLive(p) {
			return harness.Result{}, false, harness.ErrSessionBusy
		}
		return harness.Result{}, false, errLiveUnavailable
	default:
	}
	if ctx.Err() != nil {
		return harness.Result{}, false, ctx.Err()
	}
	// Discard protocol replies already queued during preparation. The reader
	// also tags receipt before dispatch, so a racing pre-turn line is ignored.
	for i := 0; i < cap(p.lines); i++ {
		select {
		case _, ok := <-p.lines:
			if !ok {
				return harness.Result{}, false, errLiveUnavailable
			}
		default:
			i = cap(p.lines)
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return harness.Result{}, false, err
	}
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	n, err := p.sendTurn(ctx, map[string]any{"type": "user", "uuid": uuid, "session_id": req.SessionID, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": req.Prompt}})
	if err != nil {
		if !c.dropLive(p) {
			return harness.Result{}, n > 0, harness.ErrSessionBusy
		}
		if ctx.Err() != nil {
			return harness.Result{}, n > 0, ctx.Err()
		}
		return harness.Result{}, n > 0, errLiveUnavailable
	}
	// From this point every error is final for this invocation, never replayed.
	approvalCtx, stopApprovals := context.WithCancel(ctx)
	var approvalWorkers sync.WaitGroup
	pendingApprovals := map[string]context.CancelFunc{}
	defer func() {
		stopApprovals()
		for _, cancel := range pendingApprovals {
			cancel()
		}
		done := make(chan struct{})
		go func() { approvalWorkers.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(12 * time.Second):
		}
	}()
	var out bytes.Buffer
	var live liveParser
	timingReq := req
	timingReq.OnTiming = func(stage string) {
		if stage != "process_started" && stage != "first_cli_event" && req.OnTiming != nil {
			req.OnTiming(stage)
		}
	}
	var observe harness.Process
	// Use a fresh observer with an already-open process-start barrier each turn.
	observe = harness.Process{OnStdoutLine: func(line []byte) {
		if req.OnEvent != nil {
			for _, ev := range live.events(line) {
				req.OnEvent(ev)
			}
		}
	}}
	harness.ObserveProcess(&observe, timingReq, Name)
	if observe.OnStarted != nil {
		observe.OnStarted()
	}
	timer := time.NewTimer(SilentStart)
	defer timer.Stop()
	var silent <-chan time.Time = timer.C
	for {
		select {
		case <-ctx.Done():
			interruptCtx, stop := context.WithTimeout(context.Background(), time.Second)
			_, _ = p.send(interruptCtx, map[string]any{"type": "control_request", "request_id": "myco-interrupt", "request": map[string]any{"subtype": "interrupt"}})
			stop()
			c.dropLive(p)
			res, _, _ := parseStream(out.String())
			return res, true, ctx.Err()
		case <-silent:
			c.dropLive(p)
			return harness.Result{SessionID: req.SessionID}, true, harness.ErrSilentStart
		case line, ok := <-p.lines:
			if !ok {
				c.dropLive(p)
				res, _, _ := parseStream(out.String())
				return res, true, errors.New("claude exited before its result; turn was not replayed")
			}
			if p.tainted.Load() {
				return harness.Result{SessionID: req.SessionID}, true, errors.New("claude emitted unsolicited output before user dispatch; turn was not replayed")
			}
			if line.beforeTurn {
				continue
			}
			data := line.data
			if req.NativeApprovalPolicy != "" {
				var control nativeControl
				if json.Unmarshal(data, &control) == nil && control.Type == "control_cancel_request" {
					if cancel := pendingApprovals[control.ID]; cancel != nil {
						cancel()
						delete(pendingApprovals, control.ID)
					}
					continue
				}
				if control.Type == "control_request" {
					if silent != nil {
						timer.Stop()
						silent = nil
					}
					if cancel := pendingApprovals[control.ID]; cancel != nil {
						cancel()
						_, _ = p.send(ctx, map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": control.ID, "error": "duplicate native approval request"}})
						continue
					}
					actx, cancel := context.WithCancel(approvalCtx)
					pendingApprovals[control.ID] = cancel
					approvalWorkers.Add(1)
					go func(control nativeControl) { defer approvalWorkers.Done(); p.answerNative(actx, req, control) }(control)
					continue
				}
			}
			var ev event
			if json.Unmarshal(data, &ev) != nil || ev.Type == "" || strings.HasPrefix(ev.Type, "control_") {
				continue
			}
			if silent != nil {
				timer.Stop()
				silent = nil
			}
			if ev.Type == "result" && (ev.UserMessageUUID != "" && ev.UserMessageUUID != uuid || len(ev.UserMessageUUIDs) != 0 && (len(ev.UserMessageUUIDs) != 1 || ev.UserMessageUUIDs[0] != uuid)) {
				return harness.Result{SessionID: req.SessionID}, true, errors.New("claude result did not match the submitted user message; turn was not replayed")
			}
			observed := data
			if ev.Type == "result" {
				observed = p.accountResult(data)
			}
			if observe.OnStdoutLine != nil {
				observe.OnStdoutLine(observed)
			}
			if out.Len()+len(data) > 8<<20 {
				out.Reset()
			}
			out.Write(data)
			out.WriteByte('\n')
			if ev.Type == "result" {
				res, e := finish(req, out.String(), nil)
				if req.SessionID != "" && res.SessionID != req.SessionID && e == nil {
					e = errors.New("claude returned a different session")
				}
				if e != nil || res.SessionID == "" {
					c.dropLive(p)
					if e == nil {
						e = errors.New("claude result did not identify its session")
					}
					return res, true, e
				}
				completed = true
				return res, true, nil
			}
		}
	}
}
