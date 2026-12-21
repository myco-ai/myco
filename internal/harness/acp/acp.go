// Package acp drives agent CLIs that speak the Agent Client Protocol
// (https://agentclientprotocol.com): JSON-RPC over the CLI's stdin and
// stdout (or CodeBuddy-compatible streamable HTTP). Processes and loaded
// sessions are retained between compatible turns. Gemini CLI
// (`gemini --acp`) is a preset; any other ACP agent works with
// harness: acp, binary and args.
package acp

import (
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

// Name is the registry key of the generic ACP harness.
const Name = "acp"

// protocolVersion is the ACP version myco speaks.
const protocolVersion = 1

// Spec describes how to start an ACP agent. Placeholders: {model} in
// ModelArgs, {dir} in DirArgs. The command line is Binary, Args, the model,
// access and directory arguments, then Sub (a subcommand that must come
// after the options, as in `cursor-agent --model m acp`).
type Spec struct {
	// Transport defaults to stdio. streamable-http uses the CodeBuddy local
	// connect endpoint, POST responses and GET notifications over SSE.
	Transport string
	Binary    string
	Args      []string
	Sub       []string
	// ModelArgs select a model, e.g. ["-m", "{model}"]. ModelConfig instead
	// names the session config option that holds the model (set with
	// session/set_config_option once the session is open).
	ModelArgs   []string
	ModelConfig string
	// AccessArgs and AccessEnv are extra arguments and KEY=VALUE variables
	// per access level (the CLI's own approval settings). Whatever the CLI
	// still asks is answered by myco from the same access level (policy).
	AccessArgs map[harness.Access][]string
	AccessEnv  map[harness.Access][]string
	// DirArgs give the agent one more directory to read, per directory.
	DirArgs []string
	// VersionArgs print the version (default --version).
	VersionArgs []string
	// Login is shown when the agent says it needs authentication.
	Login string
}

type agent struct {
	name       string
	spec       Spec
	opts       harness.Options
	mu         sync.Mutex
	transports map[string]*transport
	retiring   []*transport
	closed     bool
	turns      map[string]chan struct{}
}

// New is the factory of the generic ACP harness: runner.binary is the
// agent, runner.args its arguments (e.g. binary: opencode, args: [acp]).
func New(opts harness.Options) (harness.Harness, error) {
	if opts.Binary == "" {
		return nil, errors.New("acp: set runner.binary to the agent's command (and runner.args, e.g. [acp])")
	}
	if err := checkTransport(opts.ACPTransport); err != nil {
		return nil, err
	}
	return &agent{name: Name, spec: Spec{Binary: opts.Binary, Args: opts.Args, Transport: opts.ACPTransport}, opts: opts}, nil
}

// Preset returns the factory for a known ACP agent; runner.binary replaces
// its binary and runner.args are added to its arguments.
func Preset(name string, spec Spec) harness.Factory {
	return func(opts harness.Options) (harness.Harness, error) {
		s := spec
		if opts.Binary != "" {
			s.Binary = opts.Binary
		}
		s.Binary = harness.ResolveAgentBinary(s.Binary)
		if opts.ACPTransport != "" {
			s.Transport = opts.ACPTransport
		}
		if err := checkTransport(s.Transport); err != nil {
			return nil, err
		}
		s.Args = append(append([]string{}, spec.Args...), opts.Args...)
		return &agent{name: name, spec: s, opts: opts}, nil
	}
}

func (*agent) UnifiedMCP() {}

func (a *agent) Name() string { return a.name }

// Check implements harness.Checker.
func (a *agent) Check(ctx context.Context) harness.Check {
	v := a.spec.VersionArgs
	if len(v) == 0 {
		v = []string{"--version"}
	}
	binary, args := harness.CodeBuddyCommand(a.spec.Binary, v)
	c := harness.CheckAgentBinary(ctx, a.name, binary, args...)
	c.Binary = a.spec.Binary
	return c
}

func (a *agent) args(req harness.Request) []string {
	args := append([]string{}, a.spec.Args...)
	if model := a.model(req); model != "" && a.spec.ModelConfig == "" {
		for _, s := range a.spec.ModelArgs {
			args = append(args, strings.ReplaceAll(s, "{model}", model))
		}
	}
	args = append(args, a.spec.AccessArgs[req.AccessOr(a.opts.Access)]...)
	for _, d := range req.ExtraDirs {
		for _, s := range a.spec.DirArgs {
			args = append(args, strings.ReplaceAll(s, "{dir}", d))
		}
	}
	return append(args, a.spec.Sub...)
}

// How long the agent gets to start, and to wrap up after a cancel.
const (
	startTimeout  = 2 * time.Minute
	cancelTimeout = 10 * time.Second
	exitTimeout   = 3 * time.Second
)

func (a *agent) Run(ctx context.Context, req harness.Request) (result harness.Result, runError error) {
	req, scrub := harness.PrivateMCP(req)
	defer scrub(&result, &runError)
	cwd := req.Workdir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}

	unlock, err := a.lockTurn(ctx, req.SessionID)
	if err != nil {
		return harness.Result{}, err
	}
	defer unlock()
	t, release, err := a.acquire(ctx, req)
	if err != nil {
		return harness.Result{}, err
	}
	defer release()
	canFork := supportsResume(t.init.AgentCapabilities.SessionCapabilities.Fork)
	if req.OnEvent != nil {
		status := "unsupported"
		if canFork {
			status = "supported"
		}
		req.OnEvent(harness.Event{Kind: "fork_support", Status: status})
	}
	if req.Fork && (!canFork || req.SessionID == "") {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	c, stderr := t.c, t.stderr

	st := newStream(req.OnEvent, cwd)
	var refused []string // read after the turn (the reader is done by then)
	activeSession := req.SessionID
	pol := policy{access: req.AccessOr(a.opts.Access), dirs: append([]string{cwd}, req.ExtraDirs...), refused: &refused}
	notify := func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		var p struct {
			SessionID string          `json:"sessionId"`
			Update    json.RawMessage `json:"update"`
		}
		if json.Unmarshal(params, &p) == nil && (p.SessionID == "" || p.SessionID == activeSession || activeSession == "") {
			st.update(p.Update)
		}
	}
	request := func(method string, params json.RawMessage) (any, *rpcError) {
		if method == "session/request_permission" {
			var p permissionRequest
			_ = json.Unmarshal(params, &p)
			st.asked(p.ToolCall) // shown before it runs, even if refused
			return pol.answer(params), nil
		}
		// No fs/* or terminal/*: myco does not offer them (the agent uses
		// its own file system and shell).
		return nil, &rpcError{Code: codeMethodNotFound, Message: "myco does not provide " + method}
	}

	c.handlers(notify, request)
	defer c.handlers(nil, nil)
	sessionID := t.sessionID
	if req.Fork {
		sessionID = ""
	}
	fail := func(err error) (harness.Result, error) {
		t.stop(true) // an uncertain protocol state is never reused or replayed
		msg := a.explain(err, stderr.String())
		st.failed(msg)
		res := harness.Result{SessionID: sessionID}
		if res.SessionID == "" && !req.Fork {
			res.SessionID = req.SessionID
		}
		return res, errors.New(msg)
	}

	startCtx, cancelStart := context.WithTimeout(ctx, startTimeout)
	defer cancelStart()
	init := t.init

	if !init.AgentCapabilities.MCPCapabilities.HTTP && req.OnEvent != nil {
		for _, server := range req.MCP {
			if server.Definition.Transport == "http" {
				st := mcp.Status{Name: server.Definition.Name, Status: "unreachable", Reason: "unsupported"}
				req.OnEvent(harness.Event{Kind: "mcp_status", MCPStatus: &st})
				req.OnEvent(harness.Event{Kind: "error", Text: "MCP " + server.Definition.Name + ": agent does not support HTTP MCP; skipped."})
			}
		}
	}
	if sessionID == "" {
		if req.SessionID != "" {
			harness.Startup(req, "resuming_session")
		} else {
			harness.Startup(req, "opening_session")
		}
		if len(req.MCP) > 0 {
			harness.Startup(req, "connecting_tools")
		}
	}
	if req.Fork {
		var forked struct {
			SessionID string `json:"sessionId"`
		}
		params := map[string]any{"sessionId": req.SessionID, "cwd": cwd, "mcpServers": mcp.ACPServers(req.MCP, init.AgentCapabilities.MCPCapabilities.HTTP)}
		if err := c.call(startCtx, "session/fork", params, &forked); err != nil {
			return fail(err)
		}
		if forked.SessionID == "" || forked.SessionID == req.SessionID {
			return fail(errors.New("the agent did not create a distinct fork; source will not be prompted"))
		}
		sessionID = forked.SessionID
	}
	// The session: continue it if the agent can, else a new one.
	if sessionID == "" && req.SessionID != "" {
		params := map[string]any{"sessionId": req.SessionID, "cwd": cwd, "mcpServers": mcp.ACPServers(req.MCP, init.AgentCapabilities.MCPCapabilities.HTTP)}
		switch caps := init.AgentCapabilities; {
		case supportsResume(caps.SessionCapabilities.Resume):
			err = c.call(startCtx, "session/resume", params, nil)
			var unsupported *rpcError
			if errors.As(err, &unsupported) && unsupported.Code == codeMethodNotFound && caps.LoadSession {
				err = c.call(startCtx, "session/load", params, nil)
			}
		case caps.LoadSession:
			err = c.call(startCtx, "session/load", params, nil)
		default:
			err = errors.New("the agent cannot continue sessions")
		}
		var re *rpcError
		if err == nil {
			sessionID = req.SessionID
		} else if errors.As(err, &re) && re.Code == codeAuthRequired || ctx.Err() != nil || errors.Is(err, errClosed) {
			return fail(err)
		}
		// Otherwise (session gone, not supported): a new session.
	}
	if sessionID == "" {
		var ns struct {
			SessionID string `json:"sessionId"`
		}
		if err := c.call(startCtx, "session/new", map[string]any{"cwd": cwd, "mcpServers": mcp.ACPServers(req.MCP, init.AgentCapabilities.MCPCapabilities.HTTP)}, &ns); err != nil {
			return fail(err)
		}
		if ns.SessionID == "" {
			return fail(errors.New("the agent started no session"))
		}
		sessionID = ns.SessionID
	}
	if model := a.model(req); t.sessionID == "" && model != "" && a.spec.ModelConfig != "" {
		err := c.call(startCtx, "session/set_config_option", map[string]any{"sessionId": sessionID, "configId": a.spec.ModelConfig, "value": model}, nil)
		if err != nil {
			return fail(fmt.Errorf("model selection: %w", err))
		}
	}
	cancelStart()
	a.remember(t, sessionID)
	c.hmu.Lock()
	activeSession = sessionID
	c.hmu.Unlock()
	res := harness.Result{SessionID: sessionID}

	harness.Startup(req, "waiting_for_response")
	// The prompt turn.
	st.begin()
	type answer struct {
		resp promptResponse
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		var r promptResponse
		err := c.call(context.WithoutCancel(ctx), "session/prompt", map[string]any{
			"sessionId": sessionID,
			"prompt":    []map[string]string{{"type": "text", "text": req.Prompt}},
		}, &r)
		done <- answer{r, err}
	}()
	var ans answer
	select {
	case ans = <-done:
	case <-ctx.Done():
		// Stopped or steered: ask the agent to stop, so it saves the turn.
		_ = c.notify("session/cancel", map[string]string{"sessionId": sessionID})
		select {
		case <-done:
		case <-time.After(cancelTimeout):
			t.stop(true)
			<-done // join the reader before releasing the stream
		}
		c.handlers(nil, nil)
		st.finish(nil)
		res.Output = st.output()
		return res, fmt.Errorf("%s: %w", a.spec.Binary, context.Cause(ctx))
	}
	if ans.err != nil {
		return fail(ans.err)
	}
	c.handlers(nil, nil)
	st.finish(&ans.resp)
	res.Output = st.output()
	if res.Output == "" && len(refused) > 0 {
		// Some agents end the turn when a call is refused: say why.
		res.Output = fmt.Sprintf("Stopped: myco refused %s. This node's access (%s) does not allow it; give the node more access to let it run.",
			strings.Join(refused, ", "), accessName(req.AccessOr(a.opts.Access)))
	}
	switch ans.resp.StopReason {
	case "refusal":
		return res, errors.New("the agent refused to continue")
	case "cancelled":
		return res, errors.New("the agent cancelled the turn")
	case "max_tokens", "max_turn_requests":
		if res.Output == "" {
			return res, fmt.Errorf("the agent stopped (%s) without an answer", ans.resp.StopReason)
		}
	}
	return res, nil
}

// explain turns a failure into one line for the task's sender.
func (a *agent) explain(err error, stderr string) string {
	var re *rpcError
	switch {
	case errors.As(err, &re):
		msg := innermost(re.Message)
		if len(re.Data) > 0 && string(re.Data) != "null" && (re.Code == -32603 || re.Code == -32602) {
			msg += ": " + harness.Tail(string(re.Data), 500) // "Internal error" alone says nothing
		}
		if re.Code == codeAuthRequired {
			msg = fmt.Sprintf("%s needs a login: %s", a.spec.Binary, msg)
			if a.spec.Login != "" {
				msg += " (" + a.spec.Login + ")"
			}
		}
		return msg
	case errors.Is(err, errClosed):
		if t := harness.Tail(stderr, 1500); t != "" {
			return fmt.Sprintf("%s exited: %s", a.spec.Binary, t)
		}
		return fmt.Sprintf("%s exited (is it a version that speaks ACP?)", a.spec.Binary)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("%s did not start in time: %s", a.spec.Binary, harness.Tail(stderr, 1000))
	}
	return err.Error()
}

// innermost digs the message out of errors that wrap JSON in JSON (Gemini
// relays the API's error object as a string).
func innermost(s string) string {
	for i := 0; i < 5; i++ {
		var v struct {
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(s)), &v) != nil {
			return s
		}
		switch {
		case v.Error != nil && v.Error.Message != "":
			s = v.Error.Message
		case v.Message != "":
			s = v.Message
		default:
			return s
		}
	}
	return s
}

// tailBuffer keeps the last max bytes written.
type tailBuffer struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append([]byte{}, t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

func accessName(a harness.Access) string {
	if a == harness.AccessDefault {
		return "default: read only"
	}
	return string(a)
}

func checkTransport(t string) error {
	if t != "" && t != "stdio" && t != "streamable-http" {
		return fmt.Errorf("acp: unsupported transport %q", t)
	}
	return nil
}

func (a *agent) startConnection(ctx, procCtx context.Context, kill context.CancelFunc, req harness.Request, env []string) (*conn, *tailBuffer, func(), error) {
	if a.spec.Transport == "streamable-http" {
		return a.startHTTP(ctx, procCtx, kill, req, env)
	}
	cmd := harness.Command(procCtx, harness.Process{Binary: a.spec.Binary, Args: a.args(req), Workdir: req.Workdir, Env: env, CleanEnv: true})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderr := &tailBuffer{max: 64 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, nil, nil, fmt.Errorf("%s: %w", a.spec.Binary, err)
	}
	if req.OnTiming != nil {
		req.OnTiming("process_started")
	}
	exited := make(chan struct{})
	c := newConn(stdin)
	go func() {
		c.read(stdout)
		_ = cmd.Wait()
		close(exited)
	}()
	cleanup := func() {
		_ = stdin.Close()
		select {
		case <-exited:
		case <-time.After(exitTimeout):
			if procCtx.Err() != nil {
				kill() // explicit cancellation cleans the complete owned scope
			} else {
				_ = cmd.StopForeground() // normal turn preserves owned background children
			}
			_ = stdout.Close() // background children may still hold this pipe
			<-exited
		}
	}

	return c, stderr, cleanup, nil
}
