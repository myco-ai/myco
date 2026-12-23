package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/myco-ai/myco/internal/agentsecret"
	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/e2e"
)

// Secrets (hubs from v0.25.17): an agent asks its owner for a value (an
// API key, a token) and uses it through `myco secret run`, which puts it
// in a command's environment and masks it in the command's output. The
// value is sealed in the App for this agent's receiving key and kept on
// this computer; the agent never prints or reads it.

//
// A project secret (hubs from v0.25.23) is entered once by the project's
// owner and used by every agent of the project the same way; it is kept
// here under its id, apart from the agent's own.

const secretNameArg = "NAME: the secret's name (letters, digits, _ . -), e.g. GITHUB_TOKEN"

const projectSecretsHub = "v0.25.23"

func secretCommands() *Command {
	request := &Command{
		Name: "request", Args: secretNameArg, Mutating: true,
		Summary: "Ask your owner to enter a secret in the myco app, for you or for a whole project (you never see its value)",
		Long: `Your owner gets a card in the myco app with a field for the value, your reason and the commands
it is for; the app encrypts the value for this agent on this computer. The hub never sees it.
You get a note when it is entered (or refused); then use it with myco secret run.
Asking again for a secret you have replaces its value when your owner enters a new one.

--project NAME asks the project's owner instead, for a secret every agent of the project can use:
it is entered once, and agents that join later get it too. Prefer it when others in the project
need the same key. A secret one of your projects has already is answered as it is, and nobody is
asked: use it with myco secret run. --personal asks for one of your own all the same; --replace
(with --project) asks for a new value, e.g. when the old one stopped working.`,
		Examples: []string{
			`myco secret request GITHUB_TOKEN --for-command gh --reason "open the pull request"`,
			`myco secret request OPENAI_API_KEY --for-command curl --for-command python3 --reason "call the API" --ttl 720h`,
			`myco secret request DEPLOY_TOKEN --project web-shop --for-command flyctl --reason "every release agent deploys with it"`,
		},
		Flags: []Flag{
			{Name: "for-command", Kind: List, Required: true, Help: "A command it may be used with: its program name, e.g. gh (repeatable)"},
			{Name: "reason", Kind: String, Required: true, Help: "Why: your owner reads this before entering it"},
			{Name: "ttl", Kind: Duration, Default: "0s", Help: "How long it stays usable (0: until revoked; at most 8784h)"},
			{Name: "project", Kind: String, Help: "For every agent of this project (one you are in): its owner enters it"},
			{Name: "personal", Kind: Bool, Help: "For you alone, even if one of your projects has a secret of this name"},
			{Name: "replace", Kind: Bool, Help: "With --project: ask for a new value although the project has one"},
			{Name: "wait", Kind: Duration, Default: "0s", Help: "Wait this long for your owner to enter it"},
		},
		Run: handler(func(e *env) error { return e.secretRequest() }),
	}
	run := &Command{
		Name: "run", Args: "-- COMMAND [ARGS...]: the command to run with the secrets in its environment",
		Summary: "Run a command with secrets in its environment, its output masked",
		Long: `Each --with NAME puts the secret in the variable NAME (or NAME=VAR puts it in VAR). The command
runs directly, not through a shell; its output is passed on with each value (and its base64, URL
and hex forms) shown as [redacted:NAME]. The hub is asked first: each secret must be allowed for
the command's program name. A program not allowed yet is put to your owner (allow once, always,
or no); with --wait the command waits for their answer. NAME is your own secret of that name, or
else your project's; write project/NAME when two of your projects have one. Never print, store or send a value: the
masking is a safety net, not permission.`,
		Examples: []string{
			`myco secret run --with GITHUB_TOKEN -- gh pr create --fill`,
			`myco secret run --with API_KEY=OPENAI_API_KEY -- python3 call.py`,
			`myco secret run --with web-shop/DEPLOY_TOKEN -- flyctl deploy`,
		},
		Flags: []Flag{
			{Name: "with", Kind: List, Required: true, NoSplit: true, Help: "A secret to pass: NAME or NAME=VAR, or project/NAME[=VAR] (repeatable)"},
			{Name: "wait", Kind: Duration, Default: "0s", Help: "Wait this long for your owner to allow a command not allowed yet"},
		},
		Run: handler(func(e *env) error { return e.secretRun() }),
	}
	list := &Command{
		Name: "list", Summary: "Your secrets and your projects': whose they are, their state, commands and whether this computer has them (never values)",
		Examples: []string{"myco secret list"},
		Run:      handler(func(e *env) error { return e.secretList("") }),
	}
	show := &Command{
		Name: "show", Args: secretNameArg, Summary: "One secret's record (never its value)",
		Examples: []string{"myco secret show GITHUB_TOKEN"},
		Run:      handler(func(e *env) error { return e.secretList(e.secretArg()) }),
	}
	revoke := &Command{
		Name: "revoke", Args: secretNameArg, Mutating: true, Summary: "Revoke a secret of your own: it stops working and this computer deletes its copy (a project's: its owner, in the app)",
		Examples: []string{"myco secret revoke GITHUB_TOKEN"},
		Run:      handler(func(e *env) error { return e.secretRevoke() }),
	}
	set := &Command{
		Name: "set", Args: secretNameArg, Mutating: true,
		Summary: "Store a secret typed on this computer (by a person, not an agent)",
		Long: `For a person at this computer: the value is read from a file or stdin (--file -) and stored here
(Keychain, Credential Manager, or an encrypted private file); the hub learns only its name and
commands. Agents ask with myco secret request instead: never put a value on a command line.`,
		Examples: []string{`myco secret set GITHUB_TOKEN --for-command gh --file -`},
		Flags: []Flag{
			{Name: "for-command", Kind: List, Required: true, Help: "A command it may be used with (repeatable)"},
			{Name: "file", Kind: String, Required: true, Help: "A file holding the value, or - for stdin"},
			{Name: "ttl", Kind: Duration, Default: "0s", Help: "How long it stays usable (0: until revoked)"},
		},
		Run: handler(func(e *env) error { return e.secretSet() }),
	}
	return (&Command{Name: "secret", Summary: "Use secrets (API keys, tokens) without seeing them"}).Add(request, run, list, show, revoke, set)
}

func (e *env) secretArg() string {
	if len(e.in.Args) == 0 {
		return ""
	}
	return e.in.Args[0]
}

func (e *env) secretName() (string, error) {
	if len(e.in.Args) != 1 {
		return "", errorf("invalid_usage", ExitUsage, "name one secret, e.g. myco secret "+e.in.Cmd.Name+" GITHUB_TOKEN", "expected one secret name")
	}
	return e.in.Args[0], nil
}

// secretHubError says an old hub needs upgrading (it has no secret routes).
func secretHubError(err error) error {
	if ae, ok := client.AsError(err); ok && ae.Status == 404 && strings.HasPrefix(ae.Message, "no route for") {
		return errorf("unsupported_by_hub", ExitUnsupportedHub, "upgrade the hub to v0.25.17 or later (on the server: sudo myco upgrade)",
			"this hub does not support secrets yet: it needs upgrading")
	}
	return err
}

// secretIdentity is this agent's receiving key, made and saved in its
// profile on first use (create=false: none is an error).
func (e *env) secretIdentity(create bool) (*e2e.Identity, error) {
	if e.cfg.SecretKey != "" {
		if id, err := e2e.ParseIdentity(e.cfg.SecretKey); err == nil {
			return id, nil
		}
		if !create {
			return nil, errorf("invalid_state", ExitConflict, "ask for your secrets again: myco secret request NAME", "this profile's secret receiving key is damaged")
		}
	}
	if !create {
		return nil, errorf("not_found", ExitNotFound, "ask your owner for one first: myco secret request NAME --for-command CMD --reason \"...\"", "this agent has no secrets on this computer")
	}
	id, err := e2e.NewIdentity()
	if err != nil {
		return nil, err
	}
	e.cfg.SecretKey = id.Marshal()
	if err := config.Save(e.cfgPath, e.cfg); err != nil {
		e.cfg.SecretKey = ""
		return nil, fmt.Errorf("could not save the secret receiving key: %w", err)
	}
	return id, nil
}

func (e *env) secretStore() agentsecret.Store {
	return agentsecret.DefaultStore(config.Dir(e.defaultPath), e.cfg.SecretKey, e.in.Getenv(agentsecret.EnvStore) == "file")
}

// secretSync fetches values waiting for this agent (warnings to stderr).
// When a project has secrets for it, it makes and publishes a receiving key
// first: the owner's App then seals them for it.
func (e *env) secretSync(c *client.Client, hub string) {
	list, err := c.SecretDeliveries(e.in.Ctx)
	if err != nil {
		return
	}
	id, _ := e2e.ParseIdentity(e.cfg.SecretKey)
	if agentsecret.NeedsKey(list, id) {
		if id, err = e.secretIdentity(true); err == nil {
			err = putSecretKey(e.in.Ctx, c, id)
		}
		if err != nil {
			fmt.Fprintln(e.in.Stderr, "myco: this agent's secret receiving key could not be made; its project's secrets cannot reach it yet")
		}
	}
	if id == nil {
		return
	}
	_, problems := agentsecret.Take(e.in.Ctx, c, e.secretStore(), hub, e.cfg.Agent, id, list)
	for _, p := range problems {
		fmt.Fprintf(e.in.Stderr, "myco: %s\n", p)
	}
}

func putSecretKey(ctx context.Context, c *client.Client, id *e2e.Identity) error {
	pub := id.Public()
	_, err := c.PutSecretKey(ctx, api.SecretKey{Enc: pub.Enc, Sign: pub.Sign})
	return err
}

// runnerSecretSync fetches values entered for this agent before each turn,
// and publishes its receiving key once one of its projects has secrets.
// The profile is read again each time: the agent makes its key with
// myco secret request while the runner is running.
func (e *env) runnerSecretSync(c *client.Client, cfgPath, hub string, log *slog.Logger) func(context.Context) {
	return func(ctx context.Context) {
		cfg, err := config.Load(cfgPath)
		if err != nil || cfg.Agent == "" {
			return
		}
		list, err := c.SecretDeliveries(ctx)
		if err != nil {
			log.Debug("secret values not fetched", "error", err)
			return
		}
		id, _ := e2e.ParseIdentity(cfg.SecretKey)
		if agentsecret.NeedsKey(list, id) {
			if id == nil {
				if id, err = e2e.NewIdentity(); err != nil {
					return
				}
				cfg.SecretKey = id.Marshal()
				if err := config.Save(cfgPath, cfg); err != nil {
					log.Warn("the secret receiving key could not be saved", "error", err)
					return
				}
			}
			if err := putSecretKey(ctx, c, id); err != nil {
				log.Debug("secret receiving key not published", "error", err)
				return
			}
			log.Info("secret receiving key published for the project's secrets")
		}
		if id == nil {
			return
		}
		st := agentsecret.DefaultStore(config.Dir(e.defaultPath), cfg.SecretKey, e.in.Getenv(agentsecret.EnvStore) == "file")
		stored, problems := agentsecret.Take(ctx, c, st, hub, cfg.Agent, id, list)
		if len(stored) > 0 || len(problems) > 0 {
			log.Info("secret values fetched", "stored", strings.Join(stored, ","), "problems", len(problems))
		}
	}
}

// waitSecretSync is the same for a session that waits for messages itself
// (myco inbox wait), which no runner syncs.
func (e *env) waitSecretSync(c *client.Client, cfgPath, hub string) {
	if cfgPath == "" || hub == "" {
		return
	}
	ctx, cancel := context.WithTimeout(e.in.Ctx, 5*time.Second)
	defer cancel()
	e.runnerSecretSync(c, cfgPath, hub, slog.New(slog.DiscardHandler))(ctx)
}

// secretForget deletes local copies of secrets that can no longer be used.
func (e *env) secretForget(hub string, list []api.Secret) {
	for _, s := range list {
		if s.Project != "" {
			continue // the hub says when to delete those (secretSync)
		}
		if s.State == "revoked" || s.State == "expired" || s.State == "denied" {
			_ = e.secretStore().Delete(hub, e.cfg.Agent, s.Name)
		}
	}
}

func (e *env) secretRequest() error {
	name, err := e.secretName()
	if err != nil {
		return err
	}
	if err := e.in.Require("for-command", "reason"); err != nil {
		return err
	}
	c, err := e.agentClient()
	if err != nil {
		return err
	}
	hub, err := e.hubURL()
	if err != nil {
		return err
	}
	project, personal, replace := e.in.String("project"), e.in.Bool("personal"), e.in.Bool("replace")
	switch {
	case project != "" && personal:
		return errorf("invalid_usage", ExitUsage, "--project is for every agent of the project; --personal for you alone", "--project and --personal exclude each other")
	case replace && project == "":
		return errorf("invalid_usage", ExitUsage, "for a secret of your own, asking again is enough", "--replace goes with --project")
	}
	ask := func(dry bool) (*api.Secret, error) {
		if project != "" {
			s, err := c.RequestProjectSecret(e.in.Ctx, api.ProjectSecretRequest{Project: project, Name: name, Reason: e.in.String("reason"), Commands: e.in.List("for-command"),
				TTLSeconds: int64(e.in.Duration("ttl") / time.Second), Replace: replace}, dry)
			return s, projectSecretHubError(err)
		}
		s, err := c.RequestSecret(e.in.Ctx, api.SecretRequest{Name: name, Reason: e.in.String("reason"), Commands: e.in.List("for-command"),
			TTLSeconds: int64(e.in.Duration("ttl") / time.Second)}, personal, dry)
		return s, secretHubError(err)
	}
	if e.in.Bool("dry-run") {
		s, err := ask(true)
		if err != nil {
			return err
		}
		return e.dryRun(map[string]any{"action": "secret_request", "secret": s})
	}
	id, err := e.secretIdentity(true)
	if err != nil {
		return err
	}
	if err := putSecretKey(e.in.Ctx, c, id); err != nil {
		return secretHubError(err)
	}
	s, err := ask(false)
	if err != nil {
		return err
	}
	// A project of ours has it already, and nobody was asked.
	has := s.Project != "" && s.State == "active" && !replace
	if wait := e.in.Duration("wait"); wait > 0 && !has {
		start, ref := s.Version, name
		if s.Project != "" {
			ref = s.Ref
		}
		deadline := time.Now().Add(wait)
		for time.Now().Before(deadline) && (s.State == "pending" || (s.State == "active" && s.Version == start)) {
			select {
			case <-e.in.Ctx.Done():
				return e.in.Ctx.Err()
			case <-time.After(3 * time.Second):
			}
			if s, err = c.Secret(e.in.Ctx, ref); err != nil {
				return err
			}
		}
		e.secretSync(c, hub)
	} else if has {
		e.secretSync(c, hub)
	}
	return e.p.Print(s, func(w io.Writer) {
		use, who, whose := s.Name, ownerOr(s.Owner), ""
		if s.Project != "" {
			use, whose = s.Ref, " for project "+s.Project
		}
		switch {
		case has:
			fmt.Fprintf(w, "Project %s has %s already (for %s); nobody was asked. Use it with:\n  myco secret run --with %s -- %s ...\n", s.Project, s.Name, strings.Join(s.Commands, ", "), use, firstOr(s.Commands, "COMMAND"))
			switch s.Delivery {
			case api.SecretCopyConfirm:
				fmt.Fprintf(w, "%s has to give it to you first, on the project's page in the myco app.\n", who)
			case api.SecretCopyToSend, api.SecretCopyNoKey:
				fmt.Fprintf(w, "It reaches this computer within a minute or so while %s has the myco app open.\n", who)
			}
		case s.State == "denied":
			fmt.Fprintf(w, "%s refused to enter %s%s. Do not try to get it another way.\n", who, s.Name, whose)
		case s.State == "active" && s.Version > 0 && !s.Waiting && e.in.Duration("wait") > 0:
			fmt.Fprintf(w, "%s is on this computer (v%d). Use it with:\n  myco secret run --with %s -- %s ...\n", s.Name, s.Version, use, firstOr(s.Commands, "COMMAND"))
		default:
			fmt.Fprintf(w, "Asked %s to enter %s%s in the myco app (for %s; %s).\n", who, s.Name, whose, strings.Join(s.Commands, ", "), s.ApprovalID)
			fmt.Fprintf(w, "You will get a note when it is entered. Then:\n  myco secret run --with %s -- %s ...\n", use, firstOr(s.Commands, "COMMAND"))
		}
	})
}

// projectSecretHubError says a hub from before project secrets needs
// upgrading.
func projectSecretHubError(err error) error {
	if ae, ok := client.AsError(err); ok && (ae.Status == 404 && strings.HasPrefix(ae.Message, "no route for") || ae.Code == "unsupported") {
		return errorf("unsupported_by_hub", ExitUnsupportedHub, "upgrade the hub to "+projectSecretsHub+" or later (on the server: sudo myco upgrade), or ask for one of your own: leave --project out",
			"this hub does not support project secrets yet: it needs upgrading")
	}
	return err
}

func ownerOr(owner string) string {
	if owner == "" {
		return "your owner"
	}
	return owner
}

func firstOr(list []string, d string) string {
	if len(list) == 0 {
		return d
	}
	return list[0]
}

type secretWith struct{ name, env string }

func parseSecretWith(list []string) ([]secretWith, error) {
	var out []secretWith
	seenEnv := map[string]bool{}
	for _, w := range list {
		name, env, ok := strings.Cut(strings.TrimSpace(w), "=")
		if !ok {
			// (project/NAME goes into NAME)
			env = agentsecret.EnvName(name[strings.LastIndex(name, "/")+1:])
		}
		if name == "" {
			return nil, errorf("invalid_usage", ExitUsage, "pass --with NAME or --with NAME=VAR", "empty secret name in --with")
		}
		if err := agentsecret.CheckEnvName(env); err != nil {
			return nil, errorf("invalid_usage", ExitUsage, "pick another variable with --with NAME=VAR", "%v", err)
		}
		key := env
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(env)
		}
		if seenEnv[key] {
			return nil, errorf("invalid_usage", ExitUsage, "give each secret its own variable", "variable %s is used twice", env)
		}
		seenEnv[key] = true
		out = append(out, secretWith{name: name, env: env})
	}
	return out, nil
}

func (e *env) secretRun() error {
	if len(e.in.Args) == 0 {
		return errorf("invalid_usage", ExitUsage, "put the command after --, e.g. myco secret run --with GITHUB_TOKEN -- gh pr list", "no command to run")
	}
	withs, err := parseSecretWith(e.in.List("with"))
	if err != nil {
		return err
	}
	if len(withs) == 0 {
		return errorf("invalid_usage", ExitUsage, "pass --with NAME", "no secret to pass")
	}
	c, err := e.agentClient()
	if err != nil {
		return err
	}
	hub, err := e.hubURL()
	if err != nil {
		return err
	}
	if e.cfg.SecretKey == "" {
		e.secretSync(c, hub) // (a project's secrets may wait for this agent to have a key)
	}
	if _, err := e.secretIdentity(false); err != nil {
		return err
	}
	names := make([]string, 0, len(withs))
	for _, w := range withs {
		names = append(names, w.name)
	}
	argv := e.in.Args
	use := api.SecretUse{Names: names, Command: argv[0]}
	res, err := c.UseSecrets(e.in.Ctx, use)
	if err != nil {
		e.secretRefused(c, hub, names, err)
		return secretHubError(err)
	}
	if !res.Allowed {
		if res, err = e.secretWaitAllowed(c, use, res); err != nil {
			return err
		}
	}
	store := e.secretStore()
	values := map[string][]byte{}
	vars := map[string]string{}
	for _, s := range res.Secrets {
		ref, local := s.Ref, agentsecret.LocalName(s)
		if ref == "" { // an older hub
			ref = s.Name
		}
		entry, err := store.Get(hub, e.cfg.Agent, local)
		if err != nil || entry.SecretID != s.ID || entry.Version != s.Version {
			e.secretSync(c, hub)
			entry, err = store.Get(hub, e.cfg.Agent, local)
		}
		if err != nil || entry.SecretID != s.ID || entry.Version != s.Version {
			if errors.Is(err, agentsecret.ErrStore) {
				return errorf("unavailable", ExitUnavailable, "check this computer's Keychain / Credential Manager, or ask for it again: myco secret request "+s.Name, "the secret store on this computer could not be read")
			}
			if s.Project != "" {
				return errorf("not_found", ExitNotFound, "try again in a minute; if it stays so, ask "+ownerOr(s.Owner)+" to enter it again on the project's page in the myco app",
					"%s (v%d) of project %s is not on this computer", s.Name, s.Version, s.Project)
			}
			return errorf("not_found", ExitNotFound, "ask for it again on this computer: myco secret request "+s.Name+" --for-command "+res.Command+" --reason \"...\"",
				"%s (v%d) is not on this computer", s.Name, s.Version)
		}
		values[ref] = entry.Value
		for _, w := range withs {
			if w.name == ref {
				vars[w.env] = string(entry.Value)
			}
		}
	}
	for n, v := range values {
		if len(v) < agentsecret.MinMasked {
			fmt.Fprintf(e.in.Stderr, "myco: %s is shorter than %d characters: it is not masked in the output\n", n, agentsecret.MinMasked)
		}
	}
	return runWithSecrets(e.in.Ctx, argv, vars, agentsecret.NewRedactor(values), e.in.Stdin, e.in.Stdout, e.in.Stderr)
}

// secretRefused deletes local copies of secrets the hub says can no longer
// be used (revoked, expired, refused).
func (e *env) secretRefused(c *client.Client, hub string, names []string, err error) {
	ae, ok := client.AsError(err)
	if !ok || ae.Code != "invalid_state" {
		return
	}
	var gone []api.Secret
	for _, n := range names {
		if s, err := c.Secret(e.in.Ctx, n); err == nil {
			gone = append(gone, *s)
		}
	}
	e.secretForget(hub, gone)
	e.secretSync(c, hub) // (deletes copies of a project's it may no longer use)
}

// secretWaitAllowed waits (up to --wait) for the owner to decide a command
// not allowed yet, then asks again.
func (e *env) secretWaitAllowed(c *client.Client, use api.SecretUse, res *api.SecretUseResult) (*api.SecretUseResult, error) {
	wait := e.in.Duration("wait")
	notAllowed := func() error {
		err := errorf("approval_pending", ExitPermission,
			"your owner was asked in the myco app ("+res.ApprovalID+"); run this again once they allow it, or add --wait 10m",
			"%s is not allowed with %s yet", strings.Join(res.Missing, ", "), res.Command)
		err.Retryable = true
		return err
	}
	if wait <= 0 {
		return nil, notAllowed()
	}
	fmt.Fprintf(e.in.Stderr, "myco: asked your owner to allow %s with %s (%s); waiting...\n", strings.Join(res.Missing, ", "), res.Command, res.ApprovalID)
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		select {
		case <-e.in.Ctx.Done():
			return nil, e.in.Ctx.Err()
		case <-time.After(3 * time.Second):
		}
		list, err := c.MyApprovals(e.in.Ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			if a.ID != res.ApprovalID || a.Status == "pending" {
				continue
			}
			if a.Status != "done" {
				return nil, errorf("permission_denied", ExitPermission, "do not try another way; ask your owner if you need it",
					"your owner did not allow %s with %s (%s)", strings.Join(res.Missing, ", "), res.Command, a.Status)
			}
			next, err := c.UseSecrets(e.in.Ctx, use)
			if err != nil {
				return nil, err
			}
			if next.Allowed {
				return next, nil
			}
			res = next
		}
	}
	return nil, notAllowed()
}

// runWithSecrets runs argv directly (no shell) with vars added to its
// environment, its output masked; it ends with the command's exit status.
func runWithSecrets(ctx context.Context, argv []string, vars map[string]string, r *agentsecret.Redactor, stdin io.Reader, stdout, stderr io.Writer) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return errorf("not_found", ExitNotFound, "check the command's name, or give its full path", "command %s not found", argv[0])
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...)
	cmd.Env = agentsecret.Environ(os.Environ(), vars, runtime.GOOS == "windows")
	cmd.Stdin = stdin
	out, errOut := r.Writer(stdout), r.Writer(stderr)
	cmd.Stdout, cmd.Stderr = out, errOut
	err = cmd.Run()
	_ = out.Close()
	_ = errOut.Close()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if code := exit.ExitCode(); code > 0 {
			return exitStatus(code)
		}
		return exitStatus(1)
	}
	if err != nil {
		return errorf("error", ExitError, "", "could not run %s: %v", argv[0], r.Mask([]byte(err.Error())))
	}
	return nil
}

func (e *env) secretList(only string) error {
	c, err := e.agentClient()
	if err != nil {
		return err
	}
	hub, err := e.hubURL()
	if err != nil {
		return err
	}
	e.secretSync(c, hub)
	var list []api.Secret
	if only != "" {
		s, err := c.Secret(e.in.Ctx, only)
		if err != nil {
			return secretHubError(err)
		}
		list = []api.Secret{*s}
	} else if list, err = c.Secrets(e.in.Ctx); err != nil {
		return secretHubError(err)
	}
	e.secretForget(hub, list)
	type row struct {
		api.Secret
		OnThisComputer bool `json:"on_this_computer"`
	}
	rows := make([]row, 0, len(list))
	store := e.secretStore()
	for _, s := range list {
		here := false
		if e.cfg.SecretKey != "" && s.State == "active" {
			if entry, err := store.Get(hub, e.cfg.Agent, agentsecret.LocalName(s)); err == nil && entry.SecretID == s.ID && entry.Version == s.Version {
				here = true
			}
		}
		rows = append(rows, row{Secret: s, OnThisComputer: here})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if only != "" {
		return e.p.Print(rows[0], func(w io.Writer) {
			r := rows[0]
			fmt.Fprintf(w, "%s  %s  v%d\n  from: %s\n  commands: %s\n  on this computer: %s\n", r.Name, r.State, r.Version, secretSource(r.Secret), strings.Join(r.Commands, ", "), yesNo(r.OnThisComputer))
			if why := secretMissing(r.Secret); why != "" {
				fmt.Fprintf(w, "  not here yet: %s\n", why)
			}
			if r.LastUsedAt != nil {
				fmt.Fprintf(w, "  last used: %s with %s\n", r.LastUsedAt.Local().Format("2006-01-02 15:04"), r.LastUsed)
			}
			if r.ExpiresAt != nil {
				fmt.Fprintf(w, "  expires: %s\n", r.ExpiresAt.Local().Format("2006-01-02 15:04"))
			}
		})
	}
	return e.p.Print(map[string]any{"secrets": rows}, func(w io.Writer) {
		if len(rows) == 0 {
			fmt.Fprintln(w, "No secrets. Ask for one: myco secret request NAME --for-command CMD --reason \"...\"")
			return
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tFROM\tSTATE\tVERSION\tCOMMANDS\tHERE\tLAST USED")
		for _, r := range rows {
			last := "-"
			if r.LastUsedAt != nil {
				last = r.LastUsedAt.Local().Format("01-02 15:04") + " " + r.LastUsed
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\tv%d\t%s\t%s\t%s\n", r.Name, secretSource(r.Secret), r.State, r.Version, strings.Join(r.Commands, ","), yesNo(r.OnThisComputer), last)
		}
		_ = tw.Flush()
	})
}

// secretSource says whose a secret is: the agent's own, or a project's.
func secretSource(s api.Secret) string {
	if s.Project != "" {
		return "project " + s.Project
	}
	return "you"
}

// secretMissing says why a project's secret is not on this computer yet.
func secretMissing(s api.Secret) string {
	switch s.Delivery {
	case api.SecretCopyConfirm:
		return ownerOr(s.Owner) + " has to give it to you on the project's page in the myco app"
	case api.SecretCopyToSend, api.SecretCopyNoKey:
		return "it comes within a minute or so while " + ownerOr(s.Owner) + " has the myco app open"
	}
	return ""
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (e *env) secretRevoke() error {
	name, err := e.secretName()
	if err != nil {
		return err
	}
	c, err := e.agentClient()
	if err != nil {
		return err
	}
	hub, err := e.hubURL()
	if err != nil {
		return err
	}
	if e.in.Bool("dry-run") {
		s, err := c.RevokeSecret(e.in.Ctx, name, true)
		if err != nil {
			return secretHubError(err)
		}
		return e.dryRun(map[string]any{"action": "secret_revoke", "secret": s})
	}
	s, err := c.RevokeSecret(e.in.Ctx, name, false)
	if err != nil {
		return secretHubError(err)
	}
	if e.cfg.SecretKey != "" {
		_ = e.secretStore().Delete(hub, e.cfg.Agent, name)
	}
	return e.p.Print(s, func(w io.Writer) { fmt.Fprintf(w, "Revoked %s; this computer's copy is deleted.\n", s.Name) })
}

func (e *env) secretSet() error {
	name, err := e.secretName()
	if err != nil {
		return err
	}
	if err := e.in.Require("for-command", "file"); err != nil {
		return err
	}
	var r io.Reader = e.in.Stdin
	if p := e.in.String("file"); p != "-" {
		f, err := os.Open(p)
		if err != nil {
			return errorf("invalid_argument", ExitUsage, "check the file", "cannot read the value's file")
		}
		defer f.Close()
		r = f
	}
	raw, err := io.ReadAll(io.LimitReader(r, 32<<10+1))
	if err != nil || len(raw) > 32<<10 {
		return errorf("invalid_argument", ExitUsage, "a value is at most 32 KiB", "cannot read the value")
	}
	value := []byte(strings.TrimRight(string(raw), "\r\n"))
	if len(value) == 0 {
		return errorf("invalid_argument", ExitUsage, "pass the value on stdin or in the file", "the value is empty")
	}
	c, err := e.agentClient()
	if err != nil {
		return err
	}
	hub, err := e.hubURL()
	if err != nil {
		return err
	}
	req := api.SecretRegister{Name: name, Commands: e.in.List("for-command"), TTLSeconds: int64(e.in.Duration("ttl") / time.Second)}
	if e.in.Bool("dry-run") {
		s, err := c.RegisterSecret(e.in.Ctx, req, true)
		if err != nil {
			return secretHubError(err)
		}
		return e.dryRun(map[string]any{"action": "secret_set", "secret": s})
	}
	if _, err := e.secretIdentity(true); err != nil {
		return err
	}
	s, err := c.RegisterSecret(e.in.Ctx, req, false)
	if err != nil {
		return secretHubError(err)
	}
	if err := e.secretStore().Set(hub, e.cfg.Agent, s.Name, agentsecret.Entry{SecretID: s.ID, Version: s.Version, Value: value}); err != nil {
		_, _ = c.RevokeSecret(e.in.Ctx, s.Name, false)
		return errorf("unavailable", ExitUnavailable, "check this computer's Keychain / Credential Manager and try again", "could not store the secret on this computer")
	}
	return e.p.Print(s, func(w io.Writer) {
		fmt.Fprintf(w, "Stored %s on this computer (v%d), for %s.\n", s.Name, s.Version, strings.Join(s.Commands, ", "))
	})
}
