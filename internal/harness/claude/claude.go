// Package claude adapts Claude Code's headless mode (`claude -p`).
package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
)

// Name is the registry key.
const Name = "claude"

// keepEnv lists CLAUDE* variables that are user configuration (where
// sessions live, how to authenticate) and must survive env cleaning.
var keepEnv = map[string]bool{
	"CLAUDE_CONFIG_DIR": true, "CLAUDE_CODE_OAUTH_TOKEN": true,
	"CLAUDE_CODE_USE_BEDROCK": true, "CLAUDE_CODE_USE_VERTEX": true, "CLAUDE_CODE_USE_FOUNDRY": true,
}

// inheritedSessionEnv returns the variables to drop when the runner itself
// runs inside a Claude Code session (CLAUDECODE is set): the parent's
// runtime/session state would otherwise leak into the headless claude, which
// can then attach to the *parent's* session instead of the agent's.
// A Codex session's thread id is always dropped: myco in the commands this
// claude runs would otherwise act as that Codex session's agent.
func inheritedSessionEnv(environ []string) []string {
	nested, codex := false, false
	var names []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "CLAUDECODE":
			nested = true
		case k == "CODEX_THREAD_ID":
			codex = true
		}
		if strings.HasPrefix(k, "CLAUDE") && !keepEnv[k] {
			names = append(names, k)
		}
	}
	if !nested {
		names = nil
	}
	if codex {
		// Started from a Codex session: myco in this claude must not act
		// as that session's agent.
		names = append(names, "CODEX_THREAD_ID")
	}
	return names
}

type claude struct {
	opts        harness.Options
	asideCaps   sync.Map
	asideGuard  func(context.Context, string, []string) ([]string, error)
	mu          sync.Mutex
	live        map[string]*liveProcess
	gates       map[string]*liveGate
	closed      bool
	idleTimeout time.Duration
	lifetime    context.Context
	cancel      context.CancelFunc
	*harness.TranscriptFinder
}

// New is the harness.Factory for Claude Code.
func New(opts harness.Options) (harness.Harness, error) {
	if opts.Binary == "" {
		opts.Binary = "claude"
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &claude{lifetime: lifetime, cancel: cancel, opts: opts, live: map[string]*liveProcess{}, gates: map[string]*liveGate{}, idleTimeout: 2 * time.Minute, TranscriptFinder: &harness.TranscriptFinder{Patterns: transcriptPatterns}}, nil
}

// transcriptPatterns: ~/.claude/projects/<project>/<session>.jsonl
func transcriptPatterns(id string) []string {
	return []string{filepath.Join(harness.HomeDir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", id+".jsonl")}
}

func (*claude) UnifiedMCP() {}

func (c *claude) Name() string { return Name }

// CanFork implements harness.Forker (claude --resume <id> --fork-session).
func (c *claude) CanFork() {}

// AppliesProvider implements harness.ProviderAware (via --settings).
func (c *claude) AppliesProvider() {}

// accessArgs maps access levels to Claude Code permission flags.
var accessArgs = map[harness.Access][]string{
	harness.AccessReadonly:  {"--permission-mode", "default", "--disallowedTools", "Edit,Write,NotebookEdit,Bash"},
	harness.AccessWorkspace: {"--permission-mode", "acceptEdits"},
	harness.AccessFull:      {"--permission-mode", "bypassPermissions"},
}

// Check implements harness.Checker.
func (c *claude) Check(ctx context.Context) harness.Check {
	return harness.CheckBinary(ctx, c.opts.Binary, "--version")
}

// configDir is Claude Code's config directory for a run with env.
func configDir(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], "CLAUDE_CONFIG_DIR="); ok && v != "" {
			return v
		}
	}
	return harness.HomeDir("CLAUDE_CONFIG_DIR", ".claude")
}

// providerKey reports whether an env name configures the model provider.
func providerKey(k string) bool {
	if strings.HasPrefix(k, "ANTHROPIC_") || strings.HasPrefix(k, "CLAUDE_CODE_USE_") {
		return true
	}
	switch k {
	case "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_SUBAGENT_MODEL", "API_TIMEOUT_MS", "AWS_REGION", "AWS_PROFILE", "CLOUD_ML_REGION":
		return true
	}
	return false
}

// providerEnvironment is the complete provider env for the private settings
// file. Provider keys left by another provider are blanked.
func providerEnvironment(p *harness.ProviderSettings, dir string, inherited ...string) map[string]string {
	env := map[string]string{}
	// Clear provider switches/credentials inherited from the service too. The
	// pinned provider then supplies its own values through --settings.
	for _, kv := range inherited {
		k, _, _ := strings.Cut(kv, "=")
		if providerKey(k) {
			env[k] = ""
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		var user struct {
			Env map[string]any `json:"env"`
		}
		if json.Unmarshal(b, &user) == nil {
			for k := range user.Env {
				if providerKey(k) {
					env[k] = ""
				}
			}
		}
	}
	if p != nil {
		for k, v := range p.Env {
			env[k] = v
		}
	}
	return env
}

func taskEnvironment(environ []string) map[string]string {
	env := map[string]string{"MYCO_RUN_CONTEXT": "", "MYCO_RUN_CONTEXT_BINDING": ""}
	for _, k := range []string{"MYCO_MESSAGE_ID", "MYCO_THREAD_ID", "MYCO_FROM", "MYCO_MESSAGE_TYPE", "MYCO_PROJECT"} {
		env[k] = ""
	}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if _, routing := env[liveEnvKey(k)]; ok && routing {
			env[liveEnvKey(k)] = v
		}
	}
	env["MYCO_RUN_CONTEXT"] = ""
	env["MYCO_RUN_CONTEXT_BINDING"] = ""
	return env
}

// providerSettingsFile keeps credentials and task defaults out of argv.
func providerSettingsFile(p *harness.ProviderSettings, dir string, inherited ...string) (string, error) {
	return providerSettingsFilePolicy(p, dir, false, inherited...)
}
func providerSettingsFilePolicy(p *harness.ProviderSettings, dir string, deny bool, inherited ...string) (string, error) {
	return settingsFile(p, dir, deny, nil, inherited...)
}

// guardHooks is the settings' PreToolUse hook of a coordinator's session.
func guardHooks(g *harness.RoleGuard) map[string]any {
	return map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": harness.GuardToolMatcher,
		"hooks":   []any{map[string]any{"type": "command", "command": g.Hook, "timeout": 20}},
	}}}
}

func settingsFile(p *harness.ProviderSettings, dir string, deny bool, guard *harness.RoleGuard, inherited ...string) (string, error) {
	env := map[string]string{}
	if p != nil {
		env = providerEnvironment(p, dir, inherited...)
	}
	// CLI settings.env has precedence over inherited process values. Pin task
	// routing here too, including the cold/unsupported-control path.
	if routing := taskEnvironment(inherited); routing["MYCO_MESSAGE_ID"] != "" {
		for k, v := range routing {
			env[k] = v
		}
	}
	s := map[string]any{"env": env}
	if deny {
		s["permissions"] = map[string]any{"denyInsteadOfPrompting": true}
	}
	if p != nil && p.Model != "" {
		s["model"] = p.Model
	}
	if guard != nil && guard.Hook != "" {
		s["hooks"] = guardHooks(guard)
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "myco-provider-*.json") // mode 0600
	if err != nil {
		return "", fmt.Errorf("provider settings: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), f.Close()
}

// event is the subset of `--output-format stream-json` events we use.
type event struct {
	UserMessageUUID  string   `json:"user_message_uuid"`
	UserMessageUUIDs []string `json:"user_message_uuids"`
	Type             string   `json:"type"`
	Subtype          string   `json:"subtype"`
	SessionID        string   `json:"session_id"`
	Result           string   `json:"result"`
	IsError          bool     `json:"is_error"`
	TotalCostUSD     float64  `json:"total_cost_usd"`
	Message          struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

func (c *claude) Run(ctx context.Context, req harness.Request) (result harness.Result, runError error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return harness.Result{}, errLiveClosed
	}
	req, scrub := harness.PrivateMCP(req)
	defer scrub(&result, &runError)
	if !req.Fork && len(c.opts.Args) == 0 {
		res, dispatched, err := c.runLive(ctx, req)
		if dispatched || err == nil || ctx.Err() != nil || errors.Is(err, harness.ErrSessionBusy) || errors.Is(err, errLiveClosed) {
			return res, err
		}
	}
	c.mu.Lock()
	closed = c.closed
	c.mu.Unlock()
	if closed {
		return harness.Result{}, errLiveClosed
	}
	if req.NativeApprovalPolicy == harness.NativeApprovalAsk {
		return harness.Result{}, errors.New("native approval ask requires Claude streaming control; one-shot fallback was not dispatched")
	}
	return c.runOnce(ctx, req)
}

func (c *claude) process(req harness.Request, streaming bool) (proc harness.Process, clean func(), err error) {
	var cleanups []func()
	clean = func() {
		for _, f := range cleanups {
			f()
		}
	}
	defer func() {
		if err != nil {
			clean()
		}
	}()
	// Prompt goes through stdin (no argv limits, no flag injection).
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
		if req.Fork {
			args = append(args, "--fork-session")
		}
	}
	if m := firstOf(req.Model, c.opts.Model); m != "" {
		args = append(args, "--model", m)
	}
	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}
	args = append(args, accessArgs[req.AccessOr(c.opts.Access)]...)
	// myco is the agent's own messaging channel (reply, hold, delegate):
	// headless runs cannot ask for approval, so allow it explicitly. Other
	// commands stay governed by the access level.
	allowed := []string{"Bash(myco:*)"}
	if req.MCPTools && req.AccessOr(c.opts.Access) != harness.AccessFull {
		allowed = append(allowed, mcpAllowRules(req.Workdir, req.Env)...)
	}
	if req.AccessOr(c.opts.Access) != harness.AccessReadonly {
		for _, server := range req.MCP {
			allowed = append(allowed, "mcp__"+toolName(server.Definition.Name))
		}
	}
	args = append(args, "--allowedTools")
	args = append(args, allowed...)
	for _, d := range req.ExtraDirs {
		args = append(args, "--add-dir", d)
	}
	if streaming || req.OnEvent != nil {
		// Text and thinking as they are written, for the live view.
		args = append(args, "--include-partial-messages")
	}
	args = append(args, c.opts.Args...)
	guard := req.RoleGuard
	if guard != nil && guard.Hook == "" {
		guard = nil
	}
	if req.Provider != nil || req.NativeApprovalPolicy != "" || guard != nil || taskEnvironment(req.Env)["MYCO_MESSAGE_ID"] != "" {
		file, err := settingsFile(req.Provider, configDir(req.Env), req.NativeApprovalPolicy == harness.NativeApprovalDeny && !streaming, guard, append(os.Environ(), req.Env...)...)
		if err != nil {
			return proc, clean, err
		}
		cleanups = append(cleanups, func() { _ = os.Remove(file) })
		args = append(args, "--settings", file)
	}
	if len(req.MCP) > 0 {
		file, cleanMCP, e := mcp.ClaudeFile(req.MCP)
		if e != nil {
			return proc, clean, e
		}
		cleanups = append(cleanups, cleanMCP)
		args = append(args, "--mcp-config", file)
	}
	proc = harness.Process{
		Binary: c.opts.Binary, Args: args, Stdin: req.Prompt, Workdir: req.Workdir,
		Env: req.Env, UnsetEnv: inheritedSessionEnv(os.Environ()),
		// stream-json starts with its init event at once: nothing at all
		// for minutes means it is stuck before the turn.
		SilentStart: SilentStart,
	}
	if streaming {
		proc.Args = append(proc.Args, "--input-format", "stream-json")
		if req.NativeApprovalPolicy != "" {
			proc.Args = append(proc.Args, "--permission-prompt-tool", "stdio")
		}
	}
	return proc, clean, nil
}

func (c *claude) runOnce(ctx context.Context, req harness.Request) (harness.Result, error) {
	if req.SessionID != "" {
		unlock, err := c.sessionGate(ctx, req.SessionID)
		if err != nil {
			return harness.Result{}, err
		}
		defer unlock()
		c.mu.Lock()
		old := c.live[req.SessionID]
		busy := old != nil && old.users != 0
		c.mu.Unlock()
		if busy {
			return harness.Result{}, harness.ErrSessionBusy
		}
		if old != nil && !c.dropLive(old) {
			return harness.Result{}, harness.ErrSessionBusy
		}
	}

	proc, clean, err := c.process(req, false)
	if err != nil {
		return harness.Result{}, err
	}
	defer clean()
	if req.OnEvent != nil {
		var live liveParser
		cost := &liveProcess{cost: sessionCost(req)}
		proc.OnStdoutLine = func(line []byte) {
			var meta struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &meta) == nil && meta.Type == "result" {
				line = cost.accountResult(line)
			}
			for _, ev := range live.events(line) {
				req.OnEvent(ev)
			}
		}
	}
	harness.ObserveProcess(&proc, req, Name)
	out, runErr := harness.Exec(ctx, proc)
	return finish(req, out.Stdout, runErr)
}

func finish(req harness.Request, stdout string, runErr error) (harness.Result, error) {
	traceEvents("claude", mcp.Redact(stdout, mcp.SecretValues(req.MCP)))
	res, final, ok := parseStream(stdout)
	if req.Fork && res.SessionID == req.SessionID && runErr == nil {
		return res, fmt.Errorf("claude did not create a copy of session %s", req.SessionID)
	}
	if parent := os.Getenv("CLAUDE_CODE_SESSION_ID"); parent != "" && res.SessionID == parent && req.SessionID != parent {
		// Never let the agent adopt the session the runner itself runs in.
		return harness.Result{}, fmt.Errorf("claude attached to the runner's own session %s; run the runner outside Claude Code or report this", parent)
	}
	switch {
	case ok && final.IsError:
		msg := final.Result
		if msg == "" {
			msg = final.Subtype
		}
		return res, fmt.Errorf("claude reported an error: %s", msg)
	case runErr != nil:
		return res, runErr
	case !ok && res.Output == "":
		return res, errors.New("claude: no result event in output")
	}
	return res, nil
}

// parseStream extracts the session id, the final answer (result event, or
// the last assistant text as a fallback) and the result event itself.
func parseStream(stdout string) (harness.Result, event, bool) {
	var (
		res   harness.Result
		final event
		found bool
	)
	sc := bufio.NewScanner(strings.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 32<<20)
	for sc.Scan() {
		var ev event
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.SessionID != "" {
			res.SessionID = ev.SessionID
		}
		switch ev.Type {
		case "assistant":
			for _, c := range ev.Message.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" && !quietLine(ev.Message.Model, ev.Message.ID, c.Text) {
					res.Output = c.Text
				}
			}
		case "result":
			final, found = ev, true
			if ev.Result != "" {
				res.Output = ev.Result
			}
		}
	}
	return res, final, found
}

// traceEvents appends raw harness output to $MYCO_TRACE_DIR/<name>.jsonl
// for debugging, when that variable is set.
func traceEvents(name, stdout string) {
	dir := os.Getenv("MYCO_TRACE_DIR")
	if dir == "" || stdout == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.OpenFile(filepath.Join(dir, name+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(stdout)
}

func firstOf(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// SilentStart is how long Claude Code may print nothing before its run is
// stopped as stuck.
var SilentStart = 5 * time.Minute
