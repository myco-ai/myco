package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
)

var errServerUnavailable = errors.New("codex app-server unavailable")
var serverStartTimeout = 12 * time.Second
var serverIdleTimeout = 2 * time.Minute
var serverCancelTimeout = 5 * time.Second
var serverUnloadTimeout = 5 * time.Second
var errNativeRetry = errors.New("retry Codex with an immutable process environment")

type serverEntry struct {
	ready  chan struct{}
	key    string
	server *appServer
	err    error
	users  int
	busy   bool
	idle   *time.Timer
}
type threadGate struct {
	token chan struct{}
	users int
}
type serverConfig struct {
	binary, dir, home, version string
	args, env, secrets         []string
	key                        string
	nativeEnv                  bool
	owner                      processwatch.Owner
	manager                    *processwatch.Manager
}

// Full fixed environments, private MCP overlays and process owners are isolation
// boundaries. Only certified native thread environments move routing values.
func (c *codex) serverConfig(ctx context.Context, req harness.Request) (serverConfig, error) {
	return c.serverConfigMode(ctx, req, true)
}

func (c *codex) serverConfigMode(ctx context.Context, req harness.Request, native bool) (serverConfig, error) {
	cfg := serverConfig{binary: c.opts.Binary, dir: req.Workdir, version: c.opts.ClientVersion}
	if cfg.version == "" {
		cfg.version = "dev"
	}
	if p, e := exec.LookPath(cfg.binary); e == nil {
		cfg.binary = p
	}
	args := extraArgs(c.opts.Args)
	cfg.args = []string{"app-server", "--listen", "stdio://"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-c" || a == "--config" || a == "--enable" || a == "--disable":
			if i+1 >= len(args) {
				return cfg, errServerUnavailable
			}
			cfg.args = append(cfg.args, a, args[i+1])
			i++
		case strings.HasPrefix(a, "--config=") || strings.HasPrefix(a, "--enable=") || strings.HasPrefix(a, "--disable="):
			cfg.args = append(cfg.args, a)
		default:
			return cfg, errServerUnavailable // retain exec-only profile switches
		}
	}
	// Enforce the same noninteractive approval policy as exec. Sandboxes still
	// constrain tools; an unexpected approval request is denied below full access.
	access := req.AccessOr(c.opts.Access)
	policy := "never"
	if req.NativeApprovalPolicy != "" {
		policy = "on-request"
	}
	cfg.args = append(cfg.args, "-c", "approval_policy="+strconv.Quote(policy))
	if access == harness.AccessFull {
		cfg.args = append(cfg.args, "-c", `sandbox_mode="danger-full-access"`)
	} else {
		cfg.args = append(cfg.args, accessArgs[access]...)
	}
	env := harness.WithoutAgentSessionEnv(append([]string{}, os.Environ()...))
	if req.EphemeralFork {
		env = nil
	}
	env = append(env, req.Env...)
	if req.Provider != nil {
		cfg.args = append(cfg.args, req.Provider.ConfigArgs...)
		env = append(env, req.Provider.EnvList()...)
	}
	cfg.nativeEnv = native && !req.Fork && nativeReuseRequested(req) && c.nativeEnvironmentSupported(ctx, cfg.binary, access)
	servers := req.MCP
	if cfg.nativeEnv {
		// Task values travel only over the thread protocol. The root and its
		// launch-time MCP configuration must not inherit a real message ID.
		servers = withoutTaskMCP(servers)
		cfg.args = append(cfg.args, "-c", "thread_unload_delay_secs=0")
	}
	ma, me, err := mcp.CodexArgs(servers)
	if err != nil {
		return cfg, err
	}
	model := req.Model
	if model == "" {
		model = c.opts.Model
	}
	if model != "" {
		cfg.args = append(cfg.args, "-c", "model="+strconv.Quote(model))
	}
	if req.Effort != "" {
		cfg.args = append(cfg.args, "-c", "model_reasoning_effort="+strconv.Quote(req.Effort))
	}
	cfg.args = append(cfg.args, ma...)
	if req.NativeApprovalPolicy != "" {
		cfg.args = append(cfg.args, "-c", `approval_policy="on-request"`, "-c", `approvals_reviewer="user"`)
	}
	env = append(env, me...)
	if req.EphemeralFork && len(c.asideWrapper) > 0 {
		original := cfg.binary
		cfg.binary = c.asideWrapper[0]
		prefix := append([]string(nil), c.asideWrapper[1:]...)
		prefix = append(prefix, original)
		cfg.args = append(prefix, cfg.args...)
	}
	values := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			if runtime.GOOS == "windows" {
				k = strings.ToUpper(k)
			}
			values[k] = v
		}
	}
	if cfg.nativeEnv {
		for _, k := range taskEnvironmentKeys {
			delete(values, k)
		}
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cfg.env = append(cfg.env, k+"="+values[k])
		upper := strings.ToUpper(k)
		if strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") || strings.HasSuffix(upper, "API_KEY") {
			if values[k] != "" {
				cfg.secrets = append(cfg.secrets, values[k])
			}
		}
	}
	cfg.secrets = append(cfg.secrets, mcp.SecretValues(req.MCP)...)
	cfg.home = values["CODEX_HOME"]
	if cfg.home == "" {
		cfg.home = filepath.Join(values["HOME"], ".codex")
		if values["HOME"] == "" {
			cfg.home = harness.HomeDir("CODEX_HOME", ".codex")
		}
	}
	manager, owner := processwatch.FromContext(ctx)
	cfg.owner, cfg.manager = owner, manager
	// Hash bytes only; never emit or persist keys, argv, env or their digest.
	sum := sha256.New()
	b, _ := json.Marshal([]any{cfg.binary, cfg.dir, cfg.args, cfg.env, req.ExtraDirs, owner, fmt.Sprintf("%p", manager)})
	sum.Write(b)
	fingerprint := func(path string) {
		if content, e := os.ReadFile(path); e == nil {
			fmt.Fprintf(sum, "%s:%x", path, sha256.Sum256(content))
		} else {
			fmt.Fprintf(sum, "%s:unreadable", path)
		}
	}
	if st, e := os.Stat(cfg.binary); e == nil {
		fmt.Fprintf(sum, "%s:%d:%d", cfg.binary, st.Size(), st.ModTime().UnixNano())
	}
	fingerprint(filepath.Join(cfg.home, "config.toml"))
	fingerprint(filepath.Join(cfg.home, "auth.json"))
	for dir := cfg.dir; dir != ""; {
		fingerprint(filepath.Join(dir, ".codex", "config.toml"))
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	cfg.key = hex.EncodeToString(sum.Sum(nil))
	if cfg.nativeEnv {
		if _, denied := c.nativePolicyDenied.Load(cfg.key); denied {
			return c.serverConfigMode(ctx, req, false)
		}
	}
	return cfg, nil
}

func (c *codex) acquireServer(ctx context.Context, req harness.Request) (*appServer, func(), error) {
	return c.acquireServerMode(ctx, req, true, false, true)
}

func (c *codex) acquireServerMode(ctx context.Context, req harness.Request, native, running, retryCancelledPrepare bool) (*appServer, func(), error) {
	cfg, err := c.serverConfigMode(ctx, req, native)
	if err != nil {
		return nil, func() {}, err
	}
	c.mu.Lock()
	poolKey := cfg.key
	entry := c.servers[poolKey]
	// Never queue a conversation behind another active turn. Each transport
	// has one active lease, so interruption/steering cannot kill another turn.
	starting := false
	if entry != nil {
		select {
		case <-entry.ready:
		default:
			starting = true
		}
	}
	if entry != nil && entry.busy && (running || !starting) {
		entry = nil
		for key, candidate := range c.servers {
			if candidate.key == cfg.key && !candidate.busy {
				poolKey, entry = key, candidate
				break
			}
		}
		if entry == nil {
			for n := 1; ; n++ {
				poolKey = cfg.key + "/" + strconv.Itoa(n)
				if c.servers[poolKey] == nil {
					break
				}
			}
		}
	}
	if entry != nil && entry.server != nil {
		select {
		case <-entry.server.done:
			c.retiring = append(c.retiring, entry.server)
			delete(c.servers, poolKey)
			entry = nil
		default:
		}
	}
	fresh := entry == nil
	var retiring []*appServer
	if fresh {
		// Retire idle transports from old env/config generations immediately.
		for key, old := range c.servers {
			if old.users == 0 && old.server != nil && old.server.cfg.owner == cfg.owner && old.server.cfg.manager == cfg.manager && old.server.cfg.key != cfg.key {
				delete(c.servers, key)
				if old.idle != nil {
					old.idle.Stop()
				}
				if old.server != nil {
					old.server.retire()
					c.retiring = append(c.retiring, old.server)
				}
			}
		}
		live := c.retiring[:0]
		seen := map[*appServer]bool{}
		for _, old := range c.retiring {
			if seen[old] {
				continue
			}
			seen[old] = true
			select {
			case <-old.exited:
				continue
			default:
			}
			live = append(live, old)
			if _, loaded := old.loadedThread(req.SessionID); req.SessionID != "" && loaded {
				retiring = append(retiring, old)
			}
		}
		c.retiring = live
		entry = &serverEntry{ready: make(chan struct{}), key: cfg.key}
		c.servers[poolKey] = entry
	}
	if entry.idle != nil {
		entry.idle.Stop()
		entry.idle = nil
	}
	entry.users++
	if running {
		entry.busy = true
	}
	c.mu.Unlock()
	release := sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		entry.users--
		if running {
			entry.busy = false
		}
		if entry.users == 0 {
			entry.idle = time.AfterFunc(serverIdleTimeout, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				if c.servers[poolKey] == entry && entry.users == 0 {
					delete(c.servers, poolKey)
					if entry.server != nil {
						entry.server.retire()
						c.retiring = append(c.retiring, entry.server)
					}
				}
			})
		}
	})
	if fresh {
		harness.Startup(req, "initializing")
		// Run cancellation must interrupt its turn, not race transport construction.
		// This process retains exactly this task/session's processwatch ownership.
		// A loaded thread retains its rollout writer until the old transport
		// exits. Reopening it early would spuriously report a busy session.
		var server *appServer
		startErr := waitForRetired(ctx, retiring)
		if startErr == nil {
			server, startErr = startAppServer(ctx, cfg, req.OnTiming)
		}
		c.mu.Lock()
		entry.server, entry.err = server, startErr
		if startErr != nil && !errors.Is(startErr, errServerUnavailable) && c.servers[poolKey] == entry {
			delete(c.servers, poolKey) // cancellation must not poison a later Prepare/Run
		}
		close(entry.ready)
		c.mu.Unlock()
	}
	select {
	case <-ctx.Done():
		release()
		return nil, func() {}, ctx.Err()
	case <-entry.ready:
	}
	if entry.err != nil {
		release()
		// A concurrent Prepare may have had a shorter lifetime than Run. No
		// turn was dispatched: initialize once with this caller's own context.
		if !fresh && retryCancelledPrepare && ctx.Err() == nil && (errors.Is(entry.err, context.Canceled) || errors.Is(entry.err, context.DeadlineExceeded)) {
			return c.acquireServerMode(ctx, req, native, running, false)
		}
		return nil, func() {}, entry.err
	}
	if !fresh && req.OnTiming != nil {
		req.OnTiming("app_server_reused")
	}
	return entry.server, release, nil
}

// No pool lock is held: other conversations may initialize or run concurrently.
func waitForRetired(ctx context.Context, servers []*appServer) error {
	for _, old := range servers {
		timer := time.NewTimer(serverCancelTimeout + 2*time.Second)
		select {
		case <-old.exited:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("%w: previous Codex transport is still releasing the session", harness.ErrSessionBusy)
		}
		timer.Stop()
	}
	return nil
}

func (c *codex) Prepare(ctx context.Context, req harness.Request) error {
	s, release, err := c.acquireServer(ctx, req)
	defer release()
	_ = s
	return err
}

// Close is useful for bounded callers and tests. Runner shutdown is also
// enforced by processwatch and the transport's idle timer.
func (c *codex) Close() {
	c.mu.Lock()
	servers := append([]*appServer{}, c.retiring...)
	c.retiring = nil
	for key, e := range c.servers {
		delete(c.servers, key)
		if e.idle != nil {
			e.idle.Stop()
		}
		if e.server != nil {
			servers = append(servers, e.server)
		}
	}
	c.mu.Unlock()
	// Stop all transports first, then reap them with one shared deadline. Never
	// hold the pool lock while waiting for OS process/pipe handles to close.
	for _, s := range servers {
		s.close()
		s.cancel()
	}
	timer := time.NewTimer(serverCancelTimeout + 2*time.Second)
	defer timer.Stop()
	for _, s := range servers {
		select {
		case <-s.exited:
		case <-timer.C:
			return
		}
	}
}

func (c *codex) threadLock(ctx context.Context, id string) (func(), error) {
	if id == "" {
		return func() {}, nil
	}
	c.mu.Lock()
	g := c.locks[id]
	if g == nil {
		g = &threadGate{token: make(chan struct{}, 1)}
		g.token <- struct{}{}
		c.locks[id] = g
	}
	g.users++
	c.mu.Unlock()
	drop := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		g.users--
		if g.users == 0 {
			delete(c.locks, id)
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

func (c *codex) runServer(ctx context.Context, req harness.Request) (harness.Result, error) {
	unlock, err := c.threadLock(ctx, req.SessionID)
	if err != nil {
		return harness.Result{}, err
	}
	defer unlock()
	result, err := c.runServerAttempt(ctx, req, true)
	if errors.Is(err, errNativeRetry) && ctx.Err() == nil {
		if req.OnTiming != nil {
			req.OnTiming("app_server_cold_fallback")
		}
		return c.runServerAttempt(ctx, req, false)
	}
	return result, err
}

func (c *codex) runServerAttempt(ctx context.Context, req harness.Request, native bool) (result harness.Result, runErr error) {
	s, release, err := c.acquireServerMode(ctx, req, native, true, true)
	if err != nil {
		return result, err
	}
	defer release()
	cfg := s.cfg
	if cfg.nativeEnv && req.OnTiming != nil {
		req.OnTiming("app_server_native_environment")
	}
	taskEnv := currentTaskEnvironment(req)
	sent := false
	defer func() {
		if runErr != nil && cfg.nativeEnv && !sent {
			// A cancelled RPC may already have loaded a thread whose ID/config
			// never reached markThread. Never return that transport to the pool.
			s.stopAndWait()
			if ctx.Err() == nil {
				result, runErr = harness.Result{}, errNativeRetry
			}
		}
	}()
	scrub := func(text string) string { return mcp.Redact(text, cfg.secrets) }
	requestCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	model := req.Model
	if model == "" {
		model = c.opts.Model
	}
	// Read Codex's effective config rather than reimplementing profile and
	// project-layer precedence. An explicit "none" must remain authoritative.
	var effective struct {
		Config struct {
			AsideModel       string                     `json:"model"`
			AsideHooks       json.RawMessage            `json:"hooks"`
			AsideNotify      json.RawMessage            `json:"notify"`
			AsideFeatures    map[string]bool            `json:"features"`
			AsideOTEL        map[string]json.RawMessage `json:"otel"`
			Summary          *string                    `json:"model_reasoning_summary"`
			MCP              map[string]json.RawMessage `json:"mcp_servers"`
			ShellEnvironment struct {
				Set         map[string]string `json:"set"`
				Inherit     string            `json:"inherit"`
				Exclude     []string          `json:"exclude"`
				IncludeOnly []string          `json:"include_only"`
				Filters     json.RawMessage   `json:"filters"`
			} `json:"shell_environment_policy"`
		} `json:"config"`
	}
	if err := s.call(requestCtx, "config/read", map[string]any{"cwd": cfg.dir, "includeLayers": false}, &effective); err != nil {
		if isMethodMissing(err) {
			return result, errServerUnavailable
		}
		return result, serverRunError(err, req.SessionID, scrub)
	}
	if req.EphemeralFork {
		if model == "" {
			model = effective.Config.AsideModel
		}
		if !c.asideModels[model] {
			return result, errServerUnavailable
		}
		// A machine-managed config can survive a fresh CODEX_HOME. Inspect the
		// effective policy before loading a fork or allowing any MCP/hook startup.
		active := func(raw json.RawMessage) bool {
			v := strings.TrimSpace(string(raw))
			return v != "" && v != "null" && v != "[]" && v != "{}" && v != "false"
		}
		if len(effective.Config.MCP) > 0 || active(effective.Config.AsideHooks) || active(effective.Config.AsideNotify) {
			return result, errServerUnavailable
		}
		for _, feature := range asideDisabledFeatures {
			if effective.Config.AsideFeatures[feature] {
				return result, errServerUnavailable
			}
		}
		for _, key := range []string{"exporter", "trace_exporter"} {
			if v := effective.Config.AsideOTEL[key]; active(v) && string(v) != `"none"` {
				return result, errServerUnavailable
			}
		}
	}
	if cfg.nativeEnv && restrictedTaskEnvironment(effective.Config.ShellEnvironment.Inherit, effective.Config.ShellEnvironment.Exclude, effective.Config.ShellEnvironment.IncludeOnly, effective.Config.ShellEnvironment.Filters, effective.Config.ShellEnvironment.Set) {
		c.nativePolicyDenied.Store(cfg.key, true)
		if req.OnTiming != nil {
			req.OnTiming("app_server_environment_policy_fallback")
		}
		return result, errNativeRetry
	}
	summary := "auto"
	if effective.Config.Summary != nil {
		summary = *effective.Config.Summary
	}
	threadConfig := map[string]any{"features.concurrent_reasoning_summaries": true}
	if cfg.nativeEnv {
		shellEnv := make(map[string]string, len(effective.Config.ShellEnvironment.Set)+len(taskEnv))
		for k, v := range effective.Config.ShellEnvironment.Set {
			shellEnv[k] = v
		}
		for k, v := range taskEnv {
			shellEnv[k] = v
		}
		threadConfig["shell_environment_policy.set"] = shellEnv
		// Stdio MCP helpers are launched per loaded thread, not by the tool
		// shell. Overlay their environment too, without changing credentials.
		for name, raw := range effective.Config.MCP {
			var definition struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(raw, &definition) == nil && definition.Command != "" {
				for k, v := range taskEnv {
					threadConfig["mcp_servers."+name+".env."+k] = v
				}
			}
		}
		for _, server := range req.MCP {
			if server.Definition.Transport != "http" {
				for k, v := range taskEnv {
					threadConfig["mcp_servers."+server.Definition.Name+".env."+k] = v
				}
			}
		}
	}
	if req.EphemeralFork {
		for _, feature := range asideDisabledFeatures {
			threadConfig["features."+feature] = false
		}
		threadConfig["web_search"] = "disabled"
		threadConfig["approval_policy"] = "never"
		threadConfig["sandbox_mode"] = "read-only"
	}
	params := map[string]any{"cwd": req.Workdir, "config": threadConfig}
	if req.EphemeralFork {
		params["sandbox"] = "read-only"
		params["approvalPolicy"] = "never"
	}
	if model != "" {
		params["model"] = model
	}
	if req.Workdir == "" {
		delete(params, "cwd")
	}
	method := "thread/start"
	if req.SessionID != "" {
		params["threadId"] = req.SessionID
		params["excludeTurns"] = true
		method = "thread/resume"
		if req.Fork {
			method = "thread/fork"
			if req.EphemeralFork {
				params["ephemeral"] = true
			}
		}
	}
	var thread struct {
		Thread struct {
			ID   string  `json:"id"`
			Path *string `json:"path"`
		} `json:"thread"`
		Model string `json:"model"`
	}
	// A loaded resume silently ignores new config. The closed notification is
	// the barrier: loaded/list can already omit a thread that is still closing.
	if cfg.nativeEnv && !req.Fork && req.SessionID != "" {
		if _, loaded := s.loadedThread(req.SessionID); loaded {
			unloadCtx, stop := context.WithTimeout(requestCtx, serverUnloadTimeout)
			err = s.unloadThread(unloadCtx, req.SessionID)
			stop()
			if err != nil {
				return result, err
			}
			if req.OnTiming != nil {
				req.OnTiming("app_server_thread_closed")
			}
		}
	}
	if loadedModel, loaded := s.loadedThread(req.SessionID); !req.Fork && req.SessionID != "" && loaded {
		thread.Thread.ID = req.SessionID
		thread.Model = loadedModel
	} else {
		if req.SessionID != "" {
			harness.Startup(req, "resuming_session")
		} else {
			harness.Startup(req, "opening_session")
		}
		if len(req.MCP) > 0 {
			harness.Startup(req, "connecting_tools")
		}
		err = s.call(requestCtx, method, params, &thread)
		if err != nil {
			if isMethodMissing(err) {
				return result, errServerUnavailable
			}
			return result, serverRunError(err, req.SessionID, scrub)
		}
		if thread.Thread.ID == "" {
			return result, errors.New("codex app-server returned no thread id")
		}
		s.markThread(thread.Thread.ID, thread.Model)
	}
	result.SessionID = thread.Thread.ID
	defer func() {
		if req.OnEvent != nil {
			if q := quotaFromPath(c.sessionPath(cfg.home, result.SessionID)); q != nil {
				req.OnEvent(harness.Event{Kind: "quota", Quota: q})
			}
		}
	}()

	if thread.Thread.Path != nil && *thread.Thread.Path != "" {
		c.paths.Store(result.SessionID, *thread.Thread.Path)
	}
	if req.OnTiming != nil {
		req.OnTiming("session_announced")
	}
	baseline, known := tokenTotal{}, true
	if req.SessionID != "" {
		if req.OnTiming != nil {
			req.OnTiming("usage_baseline_start")
		}
		if path := c.sessionPath(cfg.home, req.SessionID); path != "" {
			baseline, known = tokensFromPath(path)
		} else {
			known = false
		}
		if req.OnTiming != nil {
			req.OnTiming("usage_baseline_done")
		}
	}
	stream := newServerStream(time.Now(), baseline, known, thread.Model)
	sub := s.subscribe(result.SessionID, req.AccessOr(c.opts.Access))
	s.mu.Lock()
	sub.native = req.NativeApprovalPolicy != ""
	s.mu.Unlock()
	defer s.unsubscribe(result.SessionID, sub)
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
	previews := map[string]string{}
	turn := map[string]any{"threadId": result.SessionID, "summary": summary, "input": []map[string]any{{"type": "text", "text": req.Prompt, "text_elements": []any{}}}}
	if model != "" {
		turn["model"] = model
	}
	if req.Effort != "" {
		turn["effort"] = req.Effort
	}
	// Explicit per-run policies prevent a previously resumed thread from retaining
	// a stronger sandbox. Defaults remain the resolved CLI configuration.
	switch req.AccessOr(c.opts.Access) {
	case harness.AccessReadonly:
		turn["sandboxPolicy"] = map[string]any{"type": "readOnly"}
		turn["approvalPolicy"] = "never"
	case harness.AccessWorkspace:
		// ExtraDirs grants read access, not permission to write attachments.
		// Codex already permits reading them; only the thread cwd is writable.
		turn["sandboxPolicy"] = map[string]any{"type": "workspaceWrite", "writableRoots": []string{}, "networkAccess": true}
		turn["approvalPolicy"] = "never"
	case harness.AccessFull:
		turn["sandboxPolicy"] = map[string]any{"type": "dangerFullAccess"}
		turn["approvalPolicy"] = "never"
	}
	if g := req.RoleGuard; g != nil && !g.Unlocked {
		// A project coordinator hands code changes to members: it reads the
		// code and reaches the hub (myco), but writes no file.
		turn["sandboxPolicy"] = map[string]any{"type": "readOnly", "networkAccess": true}
		turn["approvalPolicy"] = "never"
	}
	if req.NativeApprovalPolicy != "" {
		turn["approvalPolicy"] = "on-request"
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	// From this write onward delivery may have happened. Never replay via exec.
	if req.OnTiming != nil {
		req.OnTiming("app_server_turn_start")
	}
	sent = true
	if err = s.call(requestCtx, "turn/start", turn, &started); err != nil {
		s.close() // ambiguous acceptance: kill this isolated process, do not replay
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return result, err
		}
		// ErrSessionBusy authorizes a runner retry. Even an "active writer"
		// error must not expose that retry signal after the delivery boundary.
		return result, fmt.Errorf("codex app-server turn start failed after dispatch; task was not replayed: %s", scrub(unwrapAPIError(err.Error())))
	}
	if started.Turn.ID == "" {
		s.close()
		return result, errors.New("codex app-server returned no turn id")
	}
	harness.Startup(req, "waiting_for_response")
	stream.turnID = started.Turn.ID
	modelSeen := false
	redactor := newDeltaRedactor(cfg.secrets)
	emit := func(ev harness.Event) {
		if ev.Kind == "delta" || ev.Kind == "text" || ev.Kind == "thinking" || ev.Kind == "tool" {
			if !modelSeen {
				modelSeen = true
				if req.OnTiming != nil {
					req.OnTiming("first_model_event")
				}
			}
		}
		if req.OnEvent != nil {
			if ev.Kind == "delta" {
				ev.Text = redactor.delta(ev.Stream+"/"+ev.ID, ev.Text)
				if ev.Text == "" {
					return
				}
			} else {
				ev.Text = scrub(ev.Text)
			}
			ev.Tool = scrub(ev.Tool)
			ev.ID = scrub(ev.ID)
			ev.Model = scrub(ev.Model)
			ev.Input = scrub(ev.Input)
			ev.Output = scrub(ev.Output)
			req.OnEvent(ev)
		}
	}
	for {
		select {
		case <-ctx.Done():
			interruptCtx, stop := context.WithTimeout(context.Background(), serverCancelTimeout)
			_ = s.call(interruptCtx, "turn/interrupt", map[string]any{"threadId": result.SessionID, "turnId": started.Turn.ID}, nil)
			// Wait for turn completion before permitting the same thread to resume.
			drained := false
			for !drained {
				select {
				case msg := <-sub.events:
					if msg.Method == "turn/completed" {
						var p struct{ Turn struct{ ID string } }
						_ = json.Unmarshal(msg.Params, &p)
						drained = p.Turn.ID == started.Turn.ID
					}
				case <-s.done:
					drained = true
				case <-interruptCtx.Done():
					s.close()
					drained = true
				}
			}
			stop()
			result.Output = scrub(strings.TrimSpace(stream.output))
			return result, ctx.Err()
		case <-s.done:
			return result, errors.New("codex app-server exited during the turn; task was not replayed")
		case msg := <-sub.events:
			if sub.native && len(msg.ID) > 0 && nativeApprovalMethod(msg.Method) {
				id := string(msg.ID)
				if cancel := pendingApprovals[id]; cancel != nil {
					cancel()
					_ = s.write(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32600, Message: "duplicate native approval request"}})
					continue
				}
				actx, cancel := context.WithCancel(approvalCtx)
				pendingApprovals[id] = cancel
				var p struct {
					ItemID string `json:"itemId"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				approvalWorkers.Add(1)
				go func(message rpcMessage, preview string) {
					defer approvalWorkers.Done()
					s.answerNative(actx, req, message, result.SessionID, started.Turn.ID, preview)
				}(msg, previews[p.ItemID])
				continue
			}
			if sub.native && msg.Method == "serverRequest/resolved" {
				var p struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				if cancel := pendingApprovals[string(p.RequestID)]; cancel != nil {
					cancel()
					delete(pendingApprovals, string(p.RequestID))
				}
			}
			if sub.native && msg.Method == "item/started" {
				var p struct {
					Item struct {
						ID      string `json:"id"`
						Command string `json:"command"`
						Changes []struct {
							Path string `json:"path"`
						} `json:"changes"`
					} `json:"item"`
				}
				if json.Unmarshal(msg.Params, &p) == nil {
					text := p.Item.Command
					for _, ch := range p.Item.Changes {
						text += "\n" + ch.Path
					}
					previews[p.Item.ID] = text
				}
			}
			if msg.Method == "stderr/problem" {
				emit(harness.Event{Kind: "error", Text: scrub(string(msg.Params))})
				continue
			}
			events, done, failure := stream.events(msg.Method, msg.Params)
			for _, ev := range events {
				emit(ev)
			}
			result.Output = scrub(strings.TrimSpace(stream.output))
			if done {
				if failure != "" {
					return result, serverRunError(errors.New(failure), result.SessionID, scrub)
				}
				return result, nil
			}
		}
	}
}

func (c *codex) sessionPath(home, id string) string {
	if path, ok := c.paths.Load(id); ok {
		return path.(string)
	}
	for _, pattern := range []string{filepath.Join(home, "sessions", "*", "*", "*", "rollout-*"+id+".jsonl")} {
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}
func serverRunError(err error, session string, scrub func(string) string) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	text := scrub(unwrapAPIError(err.Error()))
	if strings.Contains(text, "already has an active writer") {
		return fmt.Errorf("%w: codex thread %s is open elsewhere", harness.ErrSessionBusy, session)
	}
	return fmt.Errorf("codex app-server: %s", text)
}

// Avoid formatting provider secrets into any error, log or timing event.
func isMethodMissing(err error) bool {
	var e *rpcFailure
	return errors.As(err, &e) && e.Code == -32601
}
