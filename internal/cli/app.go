// Package cli defines myco's agent-friendly command line (noun-verb tree,
// JSON output when piped, structured errors, semantic exit codes).
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/release"
	"github.com/myco-ai/myco/internal/service"
)

// Version is set at build time via -ldflags "-X .../cli.Version=...".
var Version = "dev"

// Main runs the CLI and returns the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if osutil.Windows {
		// A Windows upgrade leaves the previous binary as myco.exe.old.
		if self, err := os.Executable(); err == nil {
			release.CleanupOld(self)
		}
	}
	return Run(ctx, args, os.Stdin, os.Stdout, os.Stderr, os.Getenv, isTerminal(os.Stdout))
}

// runCLI executes args with explicit IO after optional receipt capture.
func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, tty bool) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(stdout, Version)
		return ExitOK
	}
	root := Root()
	cmd, values, pos, err := cmdkit.Resolve(root, args)

	var help cmdkit.HelpRequest
	if errors.As(err, &help) {
		footer := ""
		if help.Command == root {
			footer = exitCodeHelp
		}
		cmdkit.WriteHelp(stdout, help.Command, footer)
		return ExitOK
	}
	p := &Printer{Format: resolveFormat(values, getenv, tty), Out: stdout, Err: stderr}
	if err != nil {
		e := toError(err, cmd.Path())
		if cmd.Path() == "myco inbox wait" {
			appendInboxWaitHint(e)
		}
		var usage *cmdkit.UsageError
		if errors.As(err, &usage) && strings.HasPrefix(usage.Message, "unknown command ") {
			if hint := unknownCommandUpgradeHint(ctx, args, getenv); hint != "" {
				e.Suggestion += "; " + hint
			}
		}
		p.PrintError(e)
		return e.Exit
	}
	var ok bool
	ctx, getenv, ok = prepareCLIContext(ctx, cmd, values, getenv, stderr)
	if !ok {
		return ExitPermission
	}
	if err := resolveContextFlags(ctx, cmd, values, getenv); err != nil {
		e := toError(err, cmd.Path())
		p.PrintError(e)
		return e.Exit
	}
	inv := cmdkit.NewInvocation(ctx, cmd, values, pos, stdin, stdout, stderr, getenv)
	notice := tty && getenv != nil && wantsUpdateNotice(cmd.Path())
	if notice {
		startUpdateRefresh(getenv) // background only; never waited for
		defer printUpdateNotice(stderr, getenv)
	}
	err = cmd.Run(inv)
	var dry dryRunDone
	var status exitStatus
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &dry):
		return ExitDryRun
	case errors.As(err, &status):
		return int(status)
	}
	e := toError(err, cmd.Path())
	if cmd.Path() == "myco inbox wait" {
		appendInboxWaitHint(e)
	}
	p.PrintError(e)
	return e.Exit
}

func resolveFormat(values map[string][]string, getenv func(string) string, tty bool) Format {
	v := ""
	if f := values["format"]; len(f) > 0 {
		v = f[len(f)-1]
	} else if getenv != nil {
		v = getenv("MYCO_FORMAT")
	}
	switch v {
	case "json":
		return FormatJSON
	case "text":
		return FormatText
	}
	if tty {
		return FormatText
	}
	return FormatJSON
}

// env bundles per-invocation dependencies for command handlers.
type env struct {
	in      *cmdkit.Invocation
	p       *Printer
	cfgPath string
	cfg     *config.Config
	// explicitConfig is true when --config / MYCO_CONFIG chose the file.
	explicitConfig bool
	// defaultPath is ~/.myco/config.yaml (profiles live next to it).
	defaultPath string
	// sessionProfiles are every identity of the session this command runs
	// in (one per workspace it joined); pickedByEnv: MYCO_AGENT chose one.
	sessionProfiles []config.Profile
	pickedByEnv     bool
	// identityChosen: sessionIdentityChoice ran (it says its choice once).
	identityChosen bool
	// copyOf: the session joined is a copy of this one (saved in its profile).
	copyOf string
}

// handler adapts a func(*env) error into a cmdkit Run func.
func handler(fn func(*env) error) func(*cmdkit.Invocation) error {
	return func(in *cmdkit.Invocation) error {
		path := in.String("config")
		explicit := path != ""
		def := config.DefaultPath()
		var sessionProfiles []config.Profile
		pickedByEnv := false
		if !explicit {
			path = def
			// Inside a known session, use that session's own identity so
			// several agents on one machine never share a config.
			if b := detectBinding(in.Getenv); b.SessionID != "" {
				if p, all, byEnv := pickSessionProfile(in.Getenv, def, b.SessionID); p != "" {
					path, sessionProfiles, pickedByEnv = p, all, byEnv
				}
			}
		}
		cfg, err := config.Load(path)
		if err != nil {
			return errorf("invalid_config", ExitUsage, "fix or remove "+path, "cannot read config %s: %v", path, err)
		}
		cfg.ApplyEnv(in.Getenv)
		if h := in.String("hub"); h != "" && in.IsSet("hub") {
			cfg.Hub = h
		}
		tty := false
		if f, ok := in.Stdout.(*os.File); ok {
			tty = isTerminal(f)
		}
		p := &Printer{Format: resolveFormat(map[string][]string{"format": nonEmpty(in.String("format"))}, in.Getenv, tty), Out: in.Stdout, Err: in.Stderr}
		return fn(&env{in: in, p: p, cfgPath: path, cfg: cfg, explicitConfig: explicit, defaultPath: def,
			sessionProfiles: sessionProfiles, pickedByEnv: pickedByEnv})
	}
}

func nonEmpty(s string) []string {
	if s == "" || s == "auto" {
		return nil
	}
	return []string{s}
}

func (e *env) hubURL() (string, error) {
	if name := e.in.String("hub-name"); name != "" && !e.in.IsSet("hub") {
		if !service.ValidHubName(name) {
			return "", errorf("invalid_argument", ExitUsage, "use 1–32 lowercase letters, digits or hyphens", "invalid hub name %q", name)
		}
		if h := e.readHubEnv()[config.EnvHub]; h != "" {
			e.cfg.Hub = h
		} else {
			return "", errorf("not_configured", ExitUsage, "check the named hub's hub.env or run myco hub list", "named hub %q is not configured here", name)
		}
	}
	if e.cfg.Hub == "" {
		// A machine that joined with a link, or the hub's own host (as root).
		if m, _ := config.LoadMachine(e.defaultPath); m != nil && m.Hub != "" {
			e.cfg.Hub = m.Hub
		} else if h := e.readHubEnv()["MYCO_HUB"]; h != "" {
			e.cfg.Hub = h
		}
	}
	if e.cfg.Hub == "" {
		return "", errorf("not_configured", ExitUsage,
			"pass --hub <url>, set MYCO_HUB, or run: myco agent register --hub <url> --name <name>",
			"no hub configured")
	}
	return e.cfg.Hub, nil
}

// agentClient returns a client authenticated as the configured agent.
func (e *env) agentClient() (*client.Client, error) {
	if err := e.autoResume(); err != nil {
		return nil, err
	}
	several, err := e.adoptProfile()
	if err != nil {
		return nil, err
	}
	e.sessionIdentityChoice()
	if e.cfg.Token == "" && len(several) > 0 && e.in.Getenv(config.EnvEnrollToken) == "" {
		return nil, severalAgentsError(several)
	}
	hub, err := e.hubURL()
	if err != nil {
		return nil, err
	}
	if e.cfg.Token == "" && e.in.Getenv(config.EnvEnrollToken) != "" {
		if err := e.autoEnroll(hub); err != nil {
			return nil, err
		}
	}
	if e.cfg.Token == "" {
		// Say the next step of a first run: the machine joins with a link,
		// then a session joins with myco join.
		hint := "add this computer first: run a join link's command (curl -fsSL <link> | bash; an admin makes one with myco link create), then run `myco join` in your Claude Code or Codex session; or set MYCO_TOKEN or MYCO_ENROLL_TOKEN"
		if m, _ := config.LoadMachine(e.defaultPath); m != nil && m.Hub != "" {
			hint = "this computer has joined " + m.Hub + ", but no agent on it has: run `myco join` in your Claude Code or Codex session (in a plain terminal it joins as an inbox-only agent); or set MYCO_TOKEN"
		}
		return nil, errorf("not_configured", ExitUsage, hint, "no agent token configured")
	}
	c, err := client.New(hub, e.cfg.Token)
	if err != nil {
		return nil, err
	}
	// Why, for what a superagent's owner has to approve.
	c.Reason = strings.TrimSpace(e.in.Getenv(EnvApprovalReason))
	if !explicitTaskContext(e.in.Ctx) {
		c.ParentMessage = strings.TrimSpace(e.in.Getenv("MYCO_MESSAGE_ID"))
		if typ := e.in.Getenv("MYCO_MESSAGE_TYPE"); typ == "task" || typ == "" {
			c.ApprovalTask = c.ParentMessage
		}
	}
	return e.withSealer(c, e.cfgPath, e.cfg), nil
}

// EnvApprovalReason says why a superagent asks for something its owner has
// to approve (sent as X-Myco-Reason; shown on the owner's card).
const EnvApprovalReason = "MYCO_APPROVAL_REASON"

// autoEnroll joins the network as the current session using
// MYCO_ENROLL_TOKEN (idempotent: the same session gets the same agent back)
// and saves the resulting credentials.
func (e *env) autoEnroll(hub string) error {
	// Never the transcript guess: this runs before any command, unasked.
	b := detectBinding(e.in.Getenv)
	if b.SessionID == "" {
		return errorf("not_configured", ExitUsage,
			"run `myco agent enroll --session-id <id> --harness <name>` to enroll explicitly",
			"MYCO_ENROLL_TOKEN is set but no session could be detected for auto-enrollment")
	}
	res, err := e.enroll(hub, e.in.Getenv(config.EnvEnrollToken), api.EnrollRequest{Binding: b}, false)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.in.Stderr, "myco: enrolled as %s (session %s); credentials saved to %s\n", res.Agent.Name, b.SessionID, e.cfgPath)
	return nil
}

// enroll calls POST /v1/enroll and, unless dry, saves hub/agent/token.
func (e *env) enroll(hub, token string, req api.EnrollRequest, dry bool) (*api.RegisterResponse, error) {
	c, err := client.New(hub, token)
	if err != nil {
		return nil, err
	}
	res, err := c.Enroll(e.in.Ctx, req, dry)
	if err != nil || dry {
		return res, err
	}
	if err := e.saveIdentity(hub, res.Agent.Name, res.Token, res.Agent.Binding); err != nil {
		return nil, fmt.Errorf("enrolled but saving config failed: %w", err)
	}
	return res, nil
}

// saveIdentity stores an agent's credentials. Identities bound to a session
// go to their own profile (~/.myco/agents/<agent>.yaml) unless a config file
// was chosen explicitly; others go to the current config file.
func (e *env) saveIdentity(hub, agent, token string, b api.Binding) error {
	// Session agents get a profile per session; exec nodes have no session
	// but still need a profile so `runner start --all` serves them.
	if e.explicitConfig || (b.SessionID == "" && b.Harness != "exec") {
		e.cfg.Hub, e.cfg.Agent, e.cfg.Token = hub, agent, token
		e.cfg.Harness, e.cfg.SessionID = b.Harness, b.SessionID
		e.cfg.Replaced = ""
		return config.Save(e.cfgPath, e.cfg)
	}
	path := profilePathFor(e.defaultPath, hub, agent)
	cfg, err := config.Load(path) // keep runner settings on re-enrollment
	if err != nil {
		return err
	}
	if cfg.Harness != "" && cfg.Harness != b.Harness {
		// Another kind of session took this name over (a handover from
		// Claude Code to Codex, say): the old CLI cannot resume it.
		cfg.Runner.Harness, cfg.Runner.Workdir, cfg.Runner.Provider, cfg.Runner.Model = "", "", "", ""
	}
	cfg.Hub, cfg.Agent, cfg.Token, cfg.Harness, cfg.SessionID = hub, agent, token, b.Harness, b.SessionID
	cfg.Replaced = ""
	if e.copyOf != "" {
		cfg.CopyOf = e.copyOf
	}
	if cfg.Runner.Harness == "" {
		cfg.Runner.Harness = runnerHarnessFor(b.Harness)
	}
	if cfg.Runner.Workdir == "" {
		cfg.Runner.Workdir = b.Workdir
	}
	// A Codex session gets workspace access unless one was chosen: without
	// a level, Codex runs in its own default sandbox, which has no network,
	// so the session could not even reach the hub with myco.
	if b.Harness == "codex" && cfg.Runner.Access == "" {
		cfg.Runner.Access = string(harness.AccessWorkspace)
	}
	if err := config.Save(path, cfg); err != nil {
		return err
	}
	e.cfgPath, e.cfg = path, cfg
	return nil
}

// runnerHarnessFor maps a binding harness to the runner adapter that can
// resume it ("" if it cannot be driven by a local runner).
func runnerHarnessFor(h string) string {
	switch h {
	case "claude", "codex", "exec", "machine":
		return h
	}
	return ""
}

// adminClient returns a client authenticated with the hub admin token.
// otherAgent is --name, or "" when it names the calling agent itself (whose
// own card is changed through /v1/me, which needs no coordinator).
func (e *env) otherAgent() string {
	n := e.in.String("name")
	if n != "" && e.cfg != nil && n == e.cfg.Agent {
		return ""
	}
	return n
}

// cardClient is for changing another agent's card (display name,
// description, labels, skills): admin or member credentials when there are
// some, else this agent's own token, which the hub accepts from a
// project coordinator for the project's other member nodes.
func (e *env) cardClient() (*client.Client, error) {
	c, err := e.adminClient()
	if err == nil {
		return c, nil
	}
	if a, aerr := e.agentClient(); aerr == nil {
		return a, nil
	}
	return nil, err
}

func (e *env) adminClient() (*client.Client, error) {
	// Inside an agent's run (a superagent's, say), its own token: the hub
	// decides what it may do as its owner, and holds what needs approval.
	// Never a person's credential that happens to be on this computer.
	if e.in.Getenv("MYCO_MESSAGE_ID") != "" && e.in.Getenv(config.EnvAdminToken) == "" && e.in.String("admin-token-file") == "" {
		return e.agentClient()
	}
	hub, tok, err := e.adminCredentials()
	if err != nil {
		if c, aerr := e.agentClient(); aerr == nil {
			return c, nil // an agent: the hub says whether it may
		}
		return nil, err
	}
	return client.New(hub, tok)
}

// adminCredentials are the hub URL and the admin (or member) token that
// adminClient uses.
func (e *env) adminCredentials() (string, string, error) {
	hub, err := e.hubURL()
	if err != nil {
		return "", "", err
	}
	tok := e.in.Getenv(config.EnvAdminToken)
	if f := e.in.String("admin-token-file"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", "", errorf("invalid_argument", ExitUsage, "", "cannot read --admin-token-file: %v", err)
		}
		tok = strings.TrimSpace(string(b))
	}
	if tok == "" {
		tok = e.readHubEnv()[config.EnvAdminToken] // on the hub's own machine
	}
	if tok == "" {
		tok = e.memberToken(hub) // a person who accepted an invite here
	}
	if tok == "" {
		return "", "", errorf("not_configured", ExitUsage,
			"set MYCO_ADMIN_TOKEN or pass --admin-token-file <path> (on the hub's own server: sudo /usr/local/bin/myco ...); a member joins with their invite link: curl -fsSL <link> | bash",
			"admin or member credentials required for this command")
	}
	return hub, tok, nil
}

// memberToken is the person's own credential for hub stored by `myco member
// accept` ("" if none).
func (e *env) memberToken(hub string) string {
	m, err := config.LoadMachine(e.defaultPath)
	if err != nil || m == nil {
		return ""
	}
	h, ok := m.For(hub)
	if !ok {
		return ""
	}
	return h.MemberToken
}

// readBody resolves --body / --body-file (use "-" for stdin).
func (e *env) readBody(bodyFlag, fileFlag string) (string, error) {
	if e.in.IsSet(bodyFlag) {
		return e.in.String(bodyFlag), nil
	}
	path := e.in.String(fileFlag)
	if path == "" {
		return "", &cmdkit.UsageError{Message: fmt.Sprintf("missing --%s or --%s", bodyFlag, fileFlag),
			Suggestion: fmt.Sprintf("pass --%s <text>, or --%s - to read stdin", bodyFlag, fileFlag), Command: e.in.Cmd.Path()}
	}
	if path == "-" {
		b, err := io.ReadAll(io.LimitReader(e.in.Stdin, 1<<20))
		return string(b), err
	}
	if err := safePath(path); err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", errorf("not_found", ExitNotFound, "check the path", "cannot read %s: %v", path, err)
	}
	return string(b), nil
}

// safePath rejects reading from credential directories.
func safePath(p string) error {
	abs, err := filepath.Abs(p)
	if err != nil {
		return err
	}
	if osutil.InCredentialDir(abs) {
		return errorf("permission_denied", ExitPermission, "send content from a regular file",
			"refusing to read %s: it is inside a credentials directory", p)
	}
	return nil
}

// dryRun prints a preview and returns the dry-run sentinel.
func (e *env) dryRun(v any) error {
	if err := e.p.Print(v, nil); err != nil {
		return err
	}
	return dryRunDone{}
}

// dryRunText is dryRun with a text rendering for --format text.
func (e *env) dryRunText(v any, text func(w io.Writer)) error {
	if err := e.p.Print(v, text); err != nil {
		return err
	}
	return dryRunDone{}
}

// hubEnvPath is where install-hub.sh keeps the admin token and local hub
// URL (root-only). `myco hub up` keeps its own in ~/.myco/hub/hub.env.
// Admin commands run on the hub's machine use them when nothing else is set.
var hubEnvPath = "/etc/myco/hub.env"

func (e *env) readHubEnv() map[string]string {
	paths := []string{filepath.Join(e.hubDir(), "hub.env"), hubEnvPath}
	if name := e.in.String("hub-name"); name != "" {
		if !service.ValidHubName(name) {
			return nil
		}
		paths = []string{filepath.Join(e.hubDirFor(name), "hub.env"), filepath.Join(filepath.Dir(hubEnvPath), "hubs", name, "hub.env")}
	}
	for _, path := range paths {
		vals, err := config.ReadEnvFile(path)
		if err != nil {
			continue
		}
		out := map[string]string{}
		for _, kv := range vals {
			if k, v, ok := strings.Cut(kv, "="); ok {
				out[k] = v
			}
		}
		return out
	}
	return nil
}
