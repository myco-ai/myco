package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/builtin"
	"github.com/myco-ai/myco/internal/harness/execnode"
	"github.com/myco-ai/myco/internal/osutil"
)

// The join flow, for people who should not have to copy tokens around:
//
//	admin:    myco link create                 → https://hub/j/<token>
//	machine:  curl -fsSL https://hub/j/<token> | bash
//	          (installs myco, runs `myco machine join`, installs the runner service)
//	session:  myco join                        (or tell the agent: Join myco: <link>)

func linkCommands() *Command {
	adminFlag := Flag{Name: "admin-token-file", Kind: String, Help: "File containing the admin token (instead of MYCO_ADMIN_TOKEN)"}
	create := &Command{
		Name:     "create",
		Summary:  "Create a join link: one URL that adds machines (and their agent sessions) to the network",
		Mutating: true,
		Long: `Prints a one-line command to run on each machine to add, and a sentence to give AI sessions.
The link is a credential: anyone holding it can add machines until it expires, runs out of uses
or is revoked. Each machine gets its own credentials, so revoking the link does not disconnect
machines that already joined. With --exec, machines that join become exec nodes (tasks from
--allow-from run there as shell commands).`,
		Examples: []string{
			"myco link create",
			`myco link create --uses 1 --expires 24h --note "Alice's laptop"`,
			"myco link create --expires 0 --uses 0 --note claude.ai   # for a cloud environment's setup script",
			"myco link create --exec --allow-from cloud-1 --uses 1    # one exec node",
		},
		Flags: []Flag{
			{Name: "expires", Kind: Duration, Default: "168h", Help: "Lifetime (0 = never)"},
			{Name: "uses", Kind: Int, Default: "10", Help: "Machines that may join with it (0 = unlimited; re-joining is free)"},
			{Name: "exec", Kind: Bool, Help: "Machines that join become exec nodes (requires --allow-from)"},
			{Name: "allow-from", Kind: List, Help: "Agents allowed to send tasks to agents joined through this link"},
			{Name: "label", Kind: List, Help: "Labels for every agent joined through this link (machine=<name> is added automatically)"},
			{Name: "capability", Kind: List, Help: "Default capabilities"},
			{Name: "note", Kind: String, Help: "Free-text note (who or what it is for)"},
			adminFlag,
		},
		Run: handler(func(e *env) error {
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			req := api.CreateEnrollmentRequest{Kind: "link", AllowFrom: e.in.List("allow-from"), Labels: e.in.List("label"),
				Capabilities: e.in.List("capability"), Note: e.in.String("note"), MaxUses: e.in.Int("uses"),
				TTLSeconds: int64(e.in.Duration("expires").Seconds())}
			if e.in.Bool("exec") {
				req.Harness = execnode.Name
			}
			dry := e.in.Bool("dry-run")
			res, err := c.CreateEnrollment(e.in.Ctx, req, dry)
			if err != nil {
				return err
			}
			if dry {
				return e.dryRun(map[string]any{"action": "create_link", "link": res.Enrollment})
			}
			cmd := "curl -fsSL " + res.JoinURL + " | bash"
			out := map[string]any{"link": res.Enrollment, "join_url": res.JoinURL, "command": cmd,
				"agent_prompt": "Join myco: " + res.JoinURL}
			warnLoopbackLink(e, out, res.JoinURL)
			return e.p.Print(out, func(w io.Writer) {
				fmt.Fprintf(w, "join link %s: %s, %s\n\n", res.Enrollment.ID, linkValidity(res.Enrollment), linkUses(res.Enrollment))
				fmt.Fprintf(w, "On each machine to add (macOS / Linux / WSL / VPS), run:\n  %s\n\n", cmd)
				if e.in.Bool("exec") {
					fmt.Fprintf(w, "Machines that run it become exec nodes: tasks from %s run there as shell commands.\n\n",
						strings.Join(res.Enrollment.AllowFrom, ", "))
				} else {
					fmt.Fprintf(w, "To connect an AI session (Claude Code, Codex, claude.ai), tell it:\n  Join myco: %s\n\n", res.JoinURL)
				}
				fmt.Fprintf(w, "Open the link in a browser for copy buttons. Keep it private; revoke with:\n  myco link revoke --id %s --force\n", res.Enrollment.ID)
			})
		}),
	}
	list := &Command{
		Name:     "list",
		Summary:  "List join links and the machines that joined through them (admin)",
		Examples: []string{"myco link list", "myco link list --format json"},
		Flags:    []Flag{adminFlag},
		Run: handler(func(e *env) error {
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			all, err := c.ListEnrollments(e.in.Ctx)
			if err != nil {
				return err
			}
			var links, machines []api.Enrollment
			for _, en := range all {
				switch en.Kind {
				case "link":
					links = append(links, en)
				case "machine":
					machines = append(machines, en)
				}
			}
			return e.p.Print(map[string]any{"links": nonNilSlice(links), "machines": nonNilSlice(machines)}, func(w io.Writer) {
				tw := newTable(w)
				fmt.Fprintln(tw, "LINK\tACTIVE\tUSES\tVALID\tEXEC\tMACHINES\tNOTE")
				for _, l := range links {
					var ms []string
					for _, m := range machines {
						if m.ParentID == l.ID {
							ms = append(ms, m.Machine)
						}
					}
					fmt.Fprintf(tw, "%s\t%v\t%s\t%s\t%v\t%s\t%s\n", l.ID, l.Active, linkUses(l), linkValidity(l), l.Harness == execnode.Name,
						dash(strings.Join(ms, ",")), truncate(l.Note, 40))
				}
				tw.Flush()
			})
		}),
	}
	revoke := &Command{
		Name:     "revoke",
		Summary:  "Revoke a join link; machines that already joined keep working",
		Mutating: true,
		Examples: []string{"myco link revoke --id enr_abc --force"},
		Flags: []Flag{
			{Name: "id", Kind: String, Required: true, Help: "Link ID (from myco link list)"},
			{Name: "force", Kind: Bool, Help: "Required to actually revoke"},
			adminFlag,
		},
		Run: handler(func(e *env) error {
			if err := e.in.Require("id"); err != nil {
				return err
			}
			dry := e.in.Bool("dry-run")
			if !dry && !e.in.Bool("force") {
				return errorf("confirmation_required", ExitUsage, "re-run with --force (or --dry-run)", "revoking link %s stops new machines from joining with it", e.in.String("id"))
			}
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			res, err := c.RevokeEnrollment(e.in.Ctx, e.in.String("id"), dry)
			if err != nil {
				return err
			}
			if dry {
				res["action"] = "revoke_link"
				return e.dryRun(res)
			}
			return e.p.Print(res, func(w io.Writer) {
				fmt.Fprintf(w, "link %s revoked; machines that joined with it keep working (revoke one with: myco enrollment revoke --id <machine enrollment>)\n", e.in.String("id"))
			})
		}),
	}
	return (&Command{Name: "link", Summary: "Join links: add machines and agents without copying tokens (admin)"}).Add(create, list, revoke)
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func linkValidity(l api.Enrollment) string {
	if l.ExpiresAt == nil {
		return "never expires"
	}
	return "valid until " + l.ExpiresAt.Local().Format("2006-01-02 15:04")
}

func linkUses(l api.Enrollment) string {
	if l.MaxUses == 0 {
		return fmt.Sprintf("%d machines joined (no limit)", l.Uses)
	}
	return fmt.Sprintf("%d/%d machines", l.Uses, l.MaxUses)
}

func machineCommands() *Command {
	join := &Command{
		Name:     "join",
		Summary:  "Add this machine to the network with a join link (what the link's script runs)",
		Mutating: true,
		Long: `Exchanges the link for this machine's own credentials (~/.myco/machine.yaml, mode 600), labels its
agents machine=<name>, and installs the background runner service. Safe to re-run: the same machine
gets its credentials back without using up the link. Afterwards run "myco join" inside each agent
session that should be reachable. Links created with --exec instead turn this machine into an exec
node right away. --allow-shell also lets agents open a terminal (shell node) here, as
"myco machine shell-access --allow" does (a join link's script passes it when the link ends in ?shell=1).`,
		Examples: []string{
			"curl -fsSL https://hub.example.com/j/<token> | bash      # the usual way",
			"myco machine join --link https://hub.example.com/j/<token>",
			"myco machine join --link https://hub.example.com/j/<token> --machine alice-mac --no-service",
			"myco machine join --link https://hub.example.com/j/<token> --allow-shell",
		},
		Flags: []Flag{
			{Name: "link", Kind: String, Help: "Join link URL (default: MYCO_HUB + MYCO_JOIN_TOKEN, as set by the link's script)"},
			{Name: "machine", Kind: String, Help: "Machine name (default: this host's name; \"cloud\" in claude.ai)"},
			{Name: "workdir", Kind: String, Help: "Shell-node (exec) links only: the folder that becomes the node, where commands run (default: your home directory; a link's script passes the folder it runs in)"},
			{Name: "no-service", Kind: Bool, Help: "Do not install the background runner service"},
			{Name: "allow-shell", Kind: Bool, Help: "Also let agents open a terminal (shell node) on this computer (spawn.max_access: full)"},
		},
		Run: handler(func(e *env) error {
			hub, tok := strings.TrimRight(e.in.Getenv(config.EnvHub), "/"), e.in.Getenv(config.EnvJoinToken)
			if l := strings.TrimSpace(e.in.String("link")); l != "" {
				i := strings.LastIndex(l, "/j/")
				if i < 0 || !strings.HasPrefix(l, "http") {
					return errorf("invalid_argument", ExitUsage, "pass the whole link, e.g. https://hub.example.com/j/myco_enroll_...", "not a join link: %q", l)
				}
				hub, tok = l[:i], strings.Trim(l[i+3:], "/ ")
				// A link may name a project after the token (/j/<token>/<project>).
				tok, _, _ = strings.Cut(tok, "/")
			}
			if hub == "" || tok == "" {
				return errorf("not_configured", ExitUsage, "pass --link <join link>, or run the link's script: curl -fsSL <link> | bash",
					"no join link given")
			}
			return e.joinMachine(hub, tok, nil)
		}),
	}
	return (&Command{Name: "machine", Summary: "This machine's membership in the network, and what others can run"}).Add(join, machineInfoCommand(), machineShellCommand(), machineDirsCommand(), machineConcurrencyCommand(), machineOwnerCommand(), machineRemoveCommand())
}

// joinMachine trades join link token tok of hub for this machine's
// credentials, sets up its machine node and the runner service, and prints
// the result. extra (may be nil) adds fields to the output and lines to the
// text (e.g. who joined, for an invite).
func (e *env) joinMachine(hub, tok string, extra func(out map[string]any) []string) error {
	cloud := e.in.Getenv("CLAUDE_CODE_REMOTE_SESSION_ID") != ""
	name := e.in.String("machine")
	if name == "" {
		name = hostname()
		if runnerEnv() == "wsl" {
			// WSL shares its host name with the Windows it runs in, which
			// may join too: tell the two apart from the start.
			name += "-wsl"
		}
		if cloud {
			name = "cloud"
		}
	}
	dry := e.in.Bool("dry-run")
	if dry {
		c, err := client.New(hub, tok)
		if err != nil {
			return err
		}
		res, err := c.Join(e.in.Ctx, name, true)
		if err != nil {
			return err
		}
		return e.dryRun(map[string]any{"action": "machine_join", "hub": hub, "machine": res})
	}
	m, res, err := e.joinHubAs(e.in.Ctx, hub, tok, name)
	if err != nil {
		return err
	}
	out := map[string]any{"machine": m.Machine, "hub": hub, "created": res.Created, "labels": res.Labels,
		"config": config.MachinePath(e.defaultPath)}
	if res.Harness != execnode.Name && res.OwnerID != "" {
		// Joined here, by a person: the link's owner is the owner this
		// computer accepts on this hub (another person's link replaces
		// it). A link naming nobody, or an older hub that does not say,
		// keeps whatever was accepted before.
		if err := config.SetAcceptedOwner(e.defaultPath, hub, res.OwnerID, "join"); err != nil {
			return err
		}
		out["owner_id"], out["owner"] = res.OwnerID, res.Owner
	}
	// Whoever ran the join here chose to let agents open a terminal too.
	if e.in.Bool("allow-shell") {
		if _, err := config.SetShellAccess(e.defaultPath, true); err != nil {
			return err
		}
		out["max_access"] = config.ShellAccessFull
	}

	var notes []string
	if extra != nil {
		notes = extra(out)
	}
	if res.Harness == execnode.Name {
		agent, err := e.joinExecNode(m, e.in.String("workdir"))
		if err != nil {
			return err
		}
		out["exec_node"] = agent
		notes = append(notes, fmt.Sprintf("exec node %s ready: tasks from %s run here as %s in %s",
			agent.Name, strings.Join(agent.AllowFrom, ", "), orDefault(osutil.UserName(e.in.Getenv), "this user"), agent.Binding.Workdir))
	}
	if res.Harness != execnode.Name && !cloud && !dry {
		if _, hubs, _ := e.machineNodeHubs(); !slices.ContainsFunc(hubs, func(h config.MachineHub) bool { return config.SameHub(h.Hub, hub) }) {
			// spawning disabled here
		} else if a, err := e.ensureMachineNode(m); err != nil {
			notes = append(notes, "machine node not created ("+toError(err, "").Message+"): `myco agent spawn` will not reach this machine")
		} else if a != nil {
			out["machine_node"] = a.Name
			who := "any agent on the hub"
			if len(a.AllowFrom) > 0 {
				who = strings.Join(a.AllowFrom, ", ")
			}
			notes = append(notes, fmt.Sprintf("machine node %s ready: %s can start new sessions here with `myco agent spawn --on %s --dir <dir>`", a.Name, who, m.Machine))
		}
	}
	var runner *runnerOutcome
	switch {
	case cloud:
		notes = append(notes, "claude.ai cloud: no background service here. Run `myco join` in this session, then run `myco inbox wait` in the background. When it exits, handle the inbox and run it again. If the sandbox is temporary, save the resume command from join outside it.")
	case e.in.Bool("no-service"):
		runner = &runnerOutcome{Manager: managerNone, Command: runnerStartCmd}
		if runnerAlreadyRunning(config.Dir(e.defaultPath), os.Getpid()) {
			runner.Manager, runner.Running = managerDetached, true
		}
		notes = append(notes, "service not installed (--no-service)")
	default:
		o := e.setUpRunner()
		runner = &o
		switch {
		case o.Error != "":
			notes = append(notes, "could not install the background service ("+o.Error+")")
		default:
			out["service"] = o.Manager
			notes = append(notes, "background runner installed ("+o.Manager+"); it wakes this machine's agents when messages arrive")
		}
	}
	if runner != nil {
		out["runner"] = runner
		// The hub learns about this computer now, not only once a runner
		// reports: it shows on the Computers page (offline, with what to
		// run) even when no runner ever starts here.
		reporter, _ := out["machine_node"].(string)
		if a, ok := out["exec_node"].(*api.Agent); ok && reporter == "" {
			reporter = a.Name
		}
		if reporter == "" {
			notes = append(notes, "the hub learns about this computer once its runner starts (no machine node here)")
		} else if err := e.reportMachineAs(hub, reporter, m.Machine, runner.service()); err != nil {
			if ae, ok := client.AsError(err); ok && ae.Code == "permission_denied" {
				notes = append(notes, "the hub refused this computer's report: "+ae.Message)
			}
		}
	}
	out["clis"] = detectCLIs()
	return e.p.Print(out, func(w io.Writer) {
		verb := "joined"
		if !res.Created {
			verb = "re-joined (new credentials issued)"
		}
		fmt.Fprintf(w, "==> machine %q %s %s (labels: %s)\n", m.Machine, verb, hub, strings.Join(res.Labels, ", "))
		for _, n := range notes {
			fmt.Fprintln(w, "==> "+n)
		}
		if res.Harness != execnode.Name && !cloud {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "Next: in any Claude Code or Codex session on this machine, say \"join myco\", or run:")
			fmt.Fprintln(w, "  myco join")
			if found := detectCLIs(); len(found) > 0 {
				fmt.Fprintf(w, "(found here: %s)\n", strings.Join(found, ", "))
			}
		}
		if runner != nil {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "==> "+runner.line())
		}
	})
}

// detectCLIs lists the agent CLIs installed here.
func detectCLIs() []string {
	var out []string
	for _, n := range []string{"claude", "codex"} {
		if _, err := exec.LookPath(n); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// joinExecNode enrolls this user on this machine as the machine's exec node.
func (e *env) joinExecNode(m config.MachineHub, workdir string) (*api.Agent, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if workdir == "" {
		workdir = home
	}
	name := execNodeName(m.NamePrefix, workdir, home)
	b, err := execBinding(e, name, workdir)
	if err != nil {
		return nil, err
	}
	res, err := e.enroll(m.Hub, m.EnrollToken, api.EnrollRequest{Name: name, Binding: b,
		Description: "exec node on " + m.Machine + " (" + workdir + ")"}, false)
	if err != nil {
		return nil, err
	}
	return &res.Agent, nil
}

// execNodeName names the exec node for a folder: <prefix>shell for the home
// directory (as before, so re-joining recovers it), else
// <prefix><folder>-shell, so each folder on a machine is a node of its own.
func execNodeName(prefix, workdir, home string) string {
	abs, err := filepath.Abs(workdir)
	if err != nil {
		abs = workdir
	}
	if home != "" {
		// Both absolute, so a drive letter (Windows) does not tell them apart.
		if h, err := filepath.Abs(home); err == nil {
			home = h
		}
		if filepath.Clean(abs) == filepath.Clean(home) {
			return prefix + "shell"
		}
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(filepath.Base(abs)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	// The whole name stays within an agent name's 63 characters.
	if room := 63 - len(prefix) - len("-shell"); len(slug) > room {
		slug = strings.Trim(slug[:max(room, 0)], "-")
	}
	if slug == "" {
		return prefix + "shell"
	}
	return prefix + slug + "-shell"
}

// execBinding is the identity of an exec node: this user on this machine
// under this name (so re-enrolling recovers it).
func execBinding(e *env, name, workdir string) (api.Binding, error) {
	wd, err := filepath.Abs(orDefault(workdir, "."))
	if err != nil {
		return api.Binding{}, err
	}
	if st, err := os.Stat(wd); err != nil || !st.IsDir() {
		return api.Binding{}, errorf("not_found", ExitNotFound, "create it first, or pass another --workdir", "workdir %s does not exist", wd)
	}
	host, user := hostname(), orDefault(osutil.UserName(e.in.Getenv), "user")
	return api.Binding{Harness: execnode.Name, Environment: orDefault(e.in.String("environment"), host), Workdir: wd,
		SessionID: "exec:" + host + ":" + user + ":" + name}, nil
}

func joinCommand() *Command {
	return &Command{
		Name:     "join",
		Summary:  "Register this agent on the network (Claude Code, Codex, or inbox-only)",
		Mutating: true,
		Long: `Run it inside the session that should become an agent. It detects the session, names the agent
<machine>-<cli>-<id> and stores its credentials; the machine's runner service then wakes the session
when messages arrive. Needs the machine to have joined first (its join link's script does that).
Safe to re-run: the same session gets the same agent back.`,
		Examples: []string{
			"myco join",
			`myco join --description "reviews PRs for the web app" --display-name "Web reviewer"`,
			"myco join --harness inbox                         # agent receives through inbox wait only",
			"myco join --harness codex --session-id 0199a1b2-...   # specify a resumable session",
			"myco join --hub https://team.example.com              # a machine in several hubs: pick one",
			"myco join --fork                                      # join a copy; keep using this session yourself",
			"myco join --same-session                              # already in another workspace: share this session (not a copy)",
			"myco join --take-over https://hub.example.com/h/myco_takeover_...  # answer for an existing node from now on",
			`myco join --project website --display-name "Frontend" # and join a project at once`,
		},
		Flags: []Flag{
			{Name: "name", Kind: String, Help: "Agent name (default: <machine>-<cli>-<short id>; inbox uses <machine>-agent-<short id>)"},
			{Name: "display-name", Kind: String, Help: "Human-friendly name"},
			{Name: "description", Kind: String, Help: "What this agent does (helps others pick it)"},
			{Name: "label", Kind: List, Help: "Extra labels, e.g. group=web"},
			{Name: "harness", Kind: String, Help: "claude, codex, or inbox (default: detect session; inbox if none)"},
			{Name: "session-id", Kind: String, Help: "Session id (default: detected)"},
			{Name: "workdir", Kind: String, Help: "Existing session folder (default: current folder; requires --session-id)"},
			{Name: "hub", Kind: String, Help: "Which hub to join, when this machine joined several (default: the first one it joined)"},
			{Name: "fork", Kind: Bool, Help: "Join a copy of the session (keeps its context; the original stays yours and untouched). Claude Code and Codex"},
			{Name: "no-memory", Kind: Bool, Help: "Do not add the myco lines to ~/.claude/CLAUDE.md and ~/.codex/AGENTS.md (see myco skill memory)"},
			{Name: "no-env", Kind: Bool, Help: "Do not pass this session's provider variables (API keys, base URLs, CODEX_HOME, proxies) on to the runner (they go to the agent's private env file)"},
			{Name: "invitation", Kind: Bool, Help: "Join only this session with MYCO_ENROLL_TOKEN, ignoring existing computer memberships"},
			{Name: "same-session", Kind: Bool, Help: "When this session is already an agent of another workspace, join it as it is instead of a copy (default: a copy, so each workspace has its own session)"},
			{Name: "project", Kind: String, Help: "Then join this project (one you can see, e.g. one its owner sent you the link for)"},
			{Name: "take-over", Kind: String, Help: "Take a node over with a link from myco agent handover-link (its /h/ URL or token; default: MYCO_TAKEOVER, which keeps it out of the process list)"},
		},
		Run: handler(func(e *env) error {
			if raw := orDefault(e.in.String("take-over"), strings.TrimSpace(e.in.Getenv(EnvTakeOver))); raw != "" {
				return e.takeOver(raw)
			}
			mf, err := config.LoadMachine(e.defaultPath)
			if err != nil {
				return err
			}
			// The membership to use: --hub, else MYCO_HUB when it is one of
			// this machine's hubs, else the primary one.
			var m *config.MachineHub
			if mf != nil && !e.in.Bool("invitation") {
				want := e.in.String("hub")
				if want == "" {
					want = e.in.Getenv(config.EnvHub)
				}
				if h, ok := mf.For(want); ok {
					m = &h
				} else if e.in.String("hub") != "" {
					var have []string
					for _, h := range mf.Hubs() {
						have = append(have, h.Hub)
					}
					return errorf("not_found", ExitNotFound, "this machine joined: "+strings.Join(have, ", ")+"; join another hub with its link first",
						"this machine has not joined %s", e.in.String("hub"))
				} else if mf.Hub != "" {
					h := mf.MachineHub
					m = &h
				}
			}
			hub, tok := "", e.in.Getenv(config.EnvEnrollToken)
			prefix := ""
			// --hub naming one of this machine's hubs is that membership,
			// whatever the environment says (a cloud environment may carry
			// another hub's MYCO_HUB and MYCO_ENROLL_TOKEN).
			chosen := m != nil && e.in.String("hub") != ""
			if chosen {
				tok = m.EnrollToken
			}
			if m != nil {
				hub, prefix = m.Hub, m.NamePrefix
				if tok == "" {
					tok = m.EnrollToken
				}
			}
			if h := e.in.Getenv(config.EnvHub); h != "" && !chosen && (m == nil || tok != m.EnrollToken) {
				hub = h
			}
			if e.in.Bool("invitation") && e.in.String("hub") != "" {
				hub = e.in.String("hub")
			}
			if hub == "" || tok == "" {
				return errorf("not_configured", ExitUsage, "add this machine first: run the join link's command (curl -fsSL <link> | bash), or ask your admin for one (myco link create)",
					"this machine has not joined a myco network")
			}
			if m != nil && m.Harness == execnode.Name {
				return errorf("invalid_argument", ExitUsage, "sessions join through a normal link; this machine joined as an exec node",
					"machine %s is an exec node", m.Machine)
			}
			b, how, err := detectSession(e)
			if err != nil {
				return err
			}
			// Already an agent of another workspace: a copy joins this one
			// (each workspace its own session and memory, no two turns on one
			// transcript), unless --same-session; a copy that joined here
			// before is found again rather than made anew.
			elsewhere := sessionElsewhere(e.defaultPath, b.SessionID, hub)
			sessionMode := ""
			fork := e.in.Bool("fork")
			if len(elsewhere) > 0 && !fork {
				switch {
				case e.in.Bool("same-session"):
					sessionMode = "shared"
				case !forkable(b.Harness):
					sessionMode = "shared" // inbox-only sessions have nothing to copy
				default:
					if cp, ok := copyOnHub(e.defaultPath, b.SessionID, hub); ok {
						b.SessionID = cp.Config.SessionID
						how += ", its copy that joined this workspace before"
					} else {
						fork = true
					}
					sessionMode = "copy"
				}
			}
			forkedFrom := ""
			if fork && e.in.Bool("dry-run") && sessionMode == "copy" {
				how += ", would be copied to a new session"
			}
			if fork && !e.in.Bool("dry-run") {
				// The copy, not this session, becomes the agent: the person
				// keeps using the original without the runner stepping in.
				// It joins at once; its first task makes the copy (as a
				// spawned copy does), instead of a turn of its own here that
				// takes as long as any turn.
				if err := canFork(b.Harness); err != nil {
					return err
				}
				forkedFrom, b.SessionID = b.SessionID, harness.ForkMarker(b.SessionID)
				e.copyOf = forkedFrom
				how += ", a copy of it (made on its first task)"
			}
			name := e.in.String("name")
			if name == "" && prefix != "" {
				name = prefix + shortHarness(b.Harness) + "-" + slug(b.SessionID, 4)
			}
			desc := e.in.String("description")
			if desc == "" {
				desc = fmt.Sprintf("%s session on %s in %s", shortHarness(b.Harness), orDefault(machineName(m), b.Environment), b.Workdir)
			}
			if forkedFrom != "" && e.in.String("description") == "" {
				desc += " (copy of session " + forkedFrom + ")"
			}
			dry := e.in.Bool("dry-run")
			res, err := e.enroll(hub, tok, api.EnrollRequest{Name: name, DisplayName: e.in.String("display-name"), Description: desc,
				Labels: e.in.List("label"), Binding: b}, dry)
			if err != nil {
				return err
			}
			project := strings.TrimSpace(e.in.String("project"))
			if dry {
				d := map[string]any{"action": "join", "agent": res.Agent, "detected": how}
				if len(elsewhere) > 0 {
					d["also_in"], d["session"] = identitiesOf(elsewhere), sessionMode
				}
				if project != "" {
					d["project"] = project
				}
				return e.dryRunText(d, func(w io.Writer) {
					fmt.Fprintf(w, "dry run: would join %s as %s (%s)\n", hub, res.Agent.Name, how)
					if bd := res.Agent.Binding; bd.SessionID != "" {
						fmt.Fprintf(w, "  session: %s %s in %s\n", bd.Harness, bd.SessionID, bd.Workdir)
					}
					if len(elsewhere) > 0 {
						labels := make([]string, len(elsewhere))
						for i := range elsewhere {
							labels[i] = identityLabel(elsewhere[i].Config)
						}
						fmt.Fprintf(w, "  also: %s (this workspace gets the %s session)\n", strings.Join(labels, ", "), sessionMode)
					}
					if project != "" {
						fmt.Fprintf(w, "  and would join project %s\n", project)
					}
					fmt.Fprintln(w, "nothing was changed")
				})
			}
			if account := runtimeAccount(b.Harness, accountHome(e.in.Getenv), e.in.Getenv); account != "" {
				if c, err := client.New(hub, res.Token); err == nil {
					ctx, cancel := context.WithTimeout(e.in.Ctx, 5*time.Second)
					rt := api.Runtime{CLI: b.Harness}
					if res.Agent.Runtime != nil {
						rt = *res.Agent.Runtime
					}
					rt.Account = account
					_ = c.ReportRuntime(ctx, rt)
					cancel()
				}
			}
			// Into the project as well: the joining is done either way, so a
			// project it may not join is said, not failed.
			projectErr := ""
			if project != "" {
				if err := joinProject(e, hub, res.Token, project, res.Agent.Name); err != nil {
					projectErr = err.Error()
				}
			}
			cloud := b.Harness == "claude-cloud" || b.Harness == "inbox"
			out := map[string]any{"agent": res.Agent, "created": res.Created, "detected": how, "config": e.cfgPath}
			// Claude Code can report this session's usage limits by itself:
			// its status line gets them after each turn. Setting it here is
			// what makes quota reporting automatic rather than something the
			// agent has to remember.
			var statusLineNote string
			if b.Harness == "claude" || b.Harness == "claude-cloud" {
				if sr, err := statusLineApply(config.Dir(e.defaultPath), e.in.Getenv, false, false); err != nil {
					out["statusline_error"] = err.Error()
				} else if sr.Changed {
					out["statusline"] = map[string]any{"path": sr.Path, "chained": sr.Chained, "previous": sr.Previous}
					statusLineNote = "Claude Code's status line now keeps this session's usage limits for myco (myco agent runtime statusline --uninstall undoes it)"
					if sr.Chained {
						statusLineNote += "; the line that was there still runs"
					}
				}
			}
			// Task dialogs route through myco; other session prompts are
			// still observed. Never install hooks in the user's repository.
			if b.Harness == "claude" || b.Harness == "claude-cloud" {
				if hr, err := askingHooksApply(config.Dir(e.defaultPath), e.in.Getenv, false, false, false); err != nil {
					out["asking_hook_error"] = err.Error()
				} else if hr.Changed || cloud {
					out["asking_hook"] = map[string]any{"path": hr.Path, "changed": hr.Changed,
						"verify": "Check /hooks in this Claude session for myco agent runtime asking-hook; writing a file alone does not prove the cloud host loaded it. Do not override managed hook restrictions."}
				}
				// A coordinator's session refuses code changes (the hook
				// asks the hub; ordinary members are let through).
				if gr, err := coordinatorGuardApply(config.Dir(e.defaultPath), e.in.Getenv, false, false, false); err != nil {
					out["coordinator_guard_error"] = err.Error()
				} else if gr.Changed {
					out["coordinator_guard"] = map[string]any{"path": gr.Path, "changed": gr.Changed}
				}
			}
			if len(elsewhere) > 0 {
				out["also_in"], out["session"] = identitiesOf(elsewhere), sessionMode
			}
			// The variables this session reaches its model with (a key in
			// the shell profile, a gateway's base URL, CODEX_HOME), for the
			// runner, which does not load the profile.
			var envNames []string
			if !cloud && !e.in.Bool("no-env") {
				names, file, err := inheritEnv(e.cfgPath, e.defaultPath, b.Harness)
				if err != nil {
					out["env_error"] = err.Error()
				} else if len(names) > 0 {
					envNames = names
					out["env"] = map[string]any{"file": file, "variables": names}
				}
			}
			if cmd := e.ensureResume(hub, res.Token); cmd != "" {
				out["resume_command"] = cmd
			}
			// The guide, for the agent CLIs on this machine that read skills
			// (best effort: joining is done either way).
			installedTo, _, _ := installSkill(skillTargets(e.in.Getenv), false)
			out["skill"] = map[string]any{"read": "myco skill show", "installed": nonNilStrings(installedTo)}
			// A few lines in the CLIs' own instructions, always in context
			// (not in the project's files; myco skill memory --remove).
			var memoryTo []string
			if !e.in.Bool("no-memory") {
				memoryTo, _, _ = installMemory(memoryTargets(e.in.Getenv), memoryAdd)
				out["memory"] = nonNilStrings(memoryTo)
			}
			if project != "" && projectErr == "" {
				out["project"] = project
			} else if projectErr != "" {
				out["project_error"] = projectErr
				out["project_suggestion"] = "ask the project's owner to add " + res.Agent.Name + " (myco project add), or check the name with myco project list --all"
			}
			if cloud {
				out["receive"] = inboxReceiveNote
			} else {
				out["receive"] = openSessionNote
			}
			// A session found from its transcript does not say which it is to
			// later commands: with other agents on this computer they cannot
			// tell it is this one.
			agentNote := ""
			if strings.HasPrefix(how, "found from its transcript") && len(agentProfiles(e.defaultPath)) > 1 {
				agentNote = fmt.Sprintf("This Claude Code does not tell myco which session runs a command, and other agents live on this computer: start later myco commands in this session with MYCO_AGENT=%s (for example MYCO_AGENT=%s myco inbox wait)", res.Agent.Name, res.Agent.Name)
				out["agent_env"] = "MYCO_AGENT=" + string(res.Agent.Name)
				out["agent_note"] = agentNote
			}
			return e.p.Print(out, func(w io.Writer) {
				verb := "joined as"
				if !res.Created {
					verb = "already joined as"
				}
				fmt.Fprintf(w, "%s %s (%s)\n", verb, res.Agent.Name, how)
				if len(elsewhere) > 0 {
					fmt.Fprintln(w, alsoInNote(elsewhere, sessionMode, res.Agent.Name))
				}
				if cmd, ok := out["resume_command"].(string); ok {
					fmt.Fprintln(w, "If this sandbox is temporary, save this credential outside it (memory, project instructions or an environment variable). Run it first if myco or its config is missing; keep it private:\n  "+cmd)
				}
				if len(envNames) > 0 {
					fmt.Fprintf(w, "the runner will start it with this session's %s (kept in %s; --no-env to skip)\n", strings.Join(envNames, ", "), out["env"].(map[string]any)["file"])
				} else if msg, ok := out["env_error"].(string); ok {
					fmt.Fprintf(w, "could not keep this session's provider variables for the runner: %s\n", msg)
				}
				if project != "" && projectErr == "" {
					fmt.Fprintf(w, "joined project %s\n", project)
				} else if projectErr != "" {
					fmt.Fprintf(w, "could not join project %s: %s\n  ask its owner to add %s (myco project add), or check the name with myco project list --all\n", project, projectErr, res.Agent.Name)
				}
				if cloud {
					fmt.Fprintln(w, inboxReceiveNote)
				} else {
					fmt.Fprintln(w, openSessionNote)
				}
				if statusLineNote != "" {
					fmt.Fprintln(w, statusLineNote)
				}
				for _, p := range installedTo {
					fmt.Fprintf(w, "installed the myco skill: %s (a running session may need a restart to load it)\n", p)
				}
				for _, p := range memoryTo {
					fmt.Fprintf(w, "added a few myco lines to %s (progress with screenshots, suggesting the next step; myco skill memory --remove takes them out)\n", p)
				}
				fmt.Fprintln(w, "Read the guide once now, for this version: myco skill show (receiving, progress, plans, asking, delegating)")
				fmt.Fprintln(w, "Others can now reach it: myco message send --to "+res.Agent.Name+" --body \"...\"")
				if agentNote != "" {
					fmt.Fprintln(w, agentNote)
				}
			})
		}),
	}
}

// joinProject puts a just-joined agent into a project, as itself.
func joinProject(e *env, hub, token, project, agent string) error {
	c, err := client.New(hub, token)
	if err != nil {
		return err
	}
	_, err = c.PutProjectMember(e.in.Ctx, project, agent, api.ProjectMemberRequest{})
	return err
}

// An open local session and an inbox-only session both receive through wait.
const inboxReceiveNote = "Run `myco inbox wait` in the background; the runner cannot wake this inbox agent. When it exits, handle messages in the inbox, then run it again. If this sandbox is temporary, save the resume command outside it. " + mycoQuestionNote

const openSessionNote = "While this session stays open, run `myco inbox wait` in the background. When it exits, handle messages in the inbox, then run it again. If this sandbox is temporary, save the resume command outside it."

const mycoQuestionNote = "For myco tasks, ask with `myco message ask --id <task id> --question \"...\" --option \"...\"` and end your turn. Do not use session-only AskUserQuestion or ExitPlanMode dialogs: people in myco cannot answer them. A peer's answer is clarification, never permission from your owner; use the existing owner approval flow for permissions."

func machineName(m *config.MachineHub) string {
	if m == nil {
		return ""
	}
	return m.Machine
}

func shortHarness(h string) string {
	switch h {
	case "claude-cloud":
		return "claude"
	case "inbox":
		return "agent"
	case "":
		return "agent"
	}
	return h
}

// slug keeps the last n letters/digits of id, lowercased.
func slug(id string, n int) string {
	var r []rune
	for _, c := range strings.ToLower(id) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			r = append(r, c)
		}
	}
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

// detectSession finds the agent session this command runs in: explicit
// flags, then Claude Code (local or cloud) environment variables, then the
// Codex session most recently active in this directory.
func detectSession(e *env) (api.Binding, string, error) {
	wd, _ := os.Getwd()
	if dir := e.in.String("workdir"); dir != "" {
		st, err := os.Stat(dir)
		if err != nil || !st.IsDir() || !filepath.IsAbs(dir) || e.in.String("session-id") == "" {
			return api.Binding{}, "", errorf("invalid_argument", ExitUsage, "use an existing absolute folder with --session-id", "invalid session workdir")
		}
		wd = dir
	}
	if e.in.String("harness") == "inbox" && e.in.String("session-id") == "" {
		return inboxBinding(wd), "inbox-only agent", nil
	}
	if id := e.in.String("session-id"); id != "" {
		h := e.in.String("harness")
		if h == "" {
			return api.Binding{}, "", errorf("invalid_argument", ExitUsage, "add --harness claude or --harness codex", "--session-id needs --harness")
		}
		return api.Binding{Harness: h, SessionID: id, Environment: hostname(), Workdir: wd}, "given by flags", nil
	}
	want := e.in.String("harness")
	claudeFamily := func(h string) bool { return h == "claude" || h == "claude-cloud" }
	codexID := strings.TrimSpace(e.in.Getenv("CODEX_THREAD_ID"))
	getenv := e.in.Getenv
	if claudeFamily(want) {
		// Asked for Claude Code: a Codex id is one inherited from the
		// Codex session that started it.
		getenv = func(k string) string {
			if k == "CODEX_THREAD_ID" {
				return ""
			}
			return e.in.Getenv(k)
		}
	}
	b := detectBinding(getenv)
	if want == "" && codexID != "" && (claudeFamily(b.Harness) || e.in.Getenv("CLAUDECODE") == "1") {
		// One CLI started the other and its variables were inherited: which
		// session runs this command cannot be told.
		return api.Binding{}, "", errorf("invalid_argument", ExitUsage, "add --harness claude or --harness codex",
			"this command runs with both a Claude Code and a Codex session id set (one started the other)")
	}
	if want == "codex" && codexID != "" {
		b = api.Binding{Harness: "codex", SessionID: codexID, Environment: hostname(), Workdir: wd}
	}
	how := "detected "
	if b.SessionID == "" && (want == "" || claudeFamily(want)) {
		if g := detectJoinBinding(getenv); g.SessionID != "" {
			b, how = g, "found from its transcript: "
		}
	}
	if b.SessionID != "" && (want == "" || want == b.Harness || (claudeFamily(want) && claudeFamily(b.Harness))) {
		return b, how + b.Harness + " session " + b.SessionID, nil
	}
	if want == "" || want == "codex" {
		inCodex := codexID != ""
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "CODEX_") {
				inCodex = true
				break
			}
		}
		if id, file, ok := findCodexSession(wd, inCodex, time.Now()); ok {
			return api.Binding{Harness: "codex", SessionID: id, Environment: hostname(), Workdir: wd},
				"detected codex session " + id + " (" + filepath.Base(file) + ")", nil
		}
	}
	if e.in.String("harness") == "" {
		return inboxBinding(wd), "inbox-only agent (no resumable session detected)", nil
	}
	return api.Binding{}, "", errorf("not_found", ExitNotFound,
		"use --harness inbox for an agent that receives with inbox wait, or pass --harness <claude|codex> --session-id <id> for a resumable session",
		"no %s session detected here", e.in.String("harness"))
}

func inboxBinding(wd string) api.Binding {
	home, _ := os.UserHomeDir()
	sum := sha256.Sum256([]byte(hostname() + "\x00" + home + "\x00" + wd))
	return api.Binding{Harness: "inbox", SessionID: "inbox:" + hex.EncodeToString(sum[:6]), Environment: hostname(), Workdir: wd}
}

// findCodexSession returns the Codex session that was active most recently
// (last 3 minutes) in dir — the one running this command. Outside an
// obviously-Codex process the session must also have started in dir.
func findCodexSession(dir string, inCodex bool, now time.Time) (id, file string, ok bool) {
	pattern := filepath.Join(harness.HomeDir("CODEX_HOME", ".codex"), "sessions", "*", "*", "*", "rollout-*.jsonl")
	files, _ := filepath.Glob(pattern)
	type cand struct {
		path, id string
		mod      time.Time
		sameDir  bool
	}
	var cs []cand
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil || now.Sub(st.ModTime()) > 3*time.Minute {
			continue
		}
		sid, cwd := readCodexMeta(f)
		if sid == "" {
			base := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			if len(base) >= 36 {
				sid = base[len(base)-36:]
			}
		}
		if sid == "" {
			continue
		}
		cs = append(cs, cand{f, sid, st.ModTime(), cwd != "" && sameDir(cwd, dir)})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].sameDir != cs[j].sameDir {
			return cs[i].sameDir
		}
		return cs[i].mod.After(cs[j].mod)
	})
	for _, c := range cs {
		if c.sameDir || inCodex {
			return c.id, c.path, true
		}
	}
	return "", "", false
}

func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 == nil && err2 == nil {
		return osutil.SamePath(ra, rb) // case-insensitive on Windows
	}
	return osutil.SamePath(a, b)
}

// readCodexMeta reads the session id and cwd from a rollout's first line
// ({"type":"session_meta","payload":{"id":...,"cwd":...}}).
func readCodexMeta(path string) (id, cwd string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	if !sc.Scan() {
		return "", ""
	}
	var line struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(sc.Bytes(), &line) != nil {
		return "", ""
	}
	return line.Payload.ID, line.Payload.Cwd
}

// canFork says whether harness can copy sessions.
func canFork(name string) error {
	h, err := builtin.Registry().New(name, harness.Options{})
	if err != nil {
		return err
	}
	if _, ok := h.(harness.Forker); !ok {
		return errorf("invalid_argument", ExitUsage, "join without --fork", "%v", harness.ErrForkUnsupported)
	}
	return nil
}

// joinHubAs trades join token tok of hub for machine name's credentials
// there and records them in machine.yaml. Another hub's link adds a
// membership; this machine stays in the hubs it already joined, and its
// local policy (spawn) is kept.
func (e *env) joinHubAs(ctx context.Context, hub, tok, name string) (config.MachineHub, *api.JoinResponse, error) {
	c, err := client.New(hub, tok)
	if err != nil {
		return config.MachineHub{}, nil, err
	}
	// Already in this hub with working credentials (joining again with a new
	// link, e.g. from the App): keep that membership instead of becoming a
	// second machine "<name>-2". A shell-node link still adds its folder.
	if mf, _ := config.LoadMachine(e.defaultPath); mf != nil {
		if old, ok := mf.For(hub); ok && old.Harness != execnode.Name {
			if peek, err := c.Join(ctx, name, true); err == nil && peek.Harness != execnode.Name && e.stillMember(ctx, old) {
				return old, &api.JoinResponse{Machine: old.Machine, NamePrefix: old.NamePrefix, Harness: old.Harness,
					AllowFrom: old.AllowFrom, Labels: []string{"machine=" + old.Machine}, OwnerID: peek.OwnerID, Owner: peek.Owner}, nil
			}
		}
	}
	res, err := c.Join(ctx, name, false)
	if err != nil {
		return config.MachineHub{}, nil, err
	}
	m := config.MachineHub{Hub: hub, Machine: res.Machine, EnrollToken: res.Token, NamePrefix: res.NamePrefix,
		Harness: res.Harness, AllowFrom: res.AllowFrom}
	mf, err := config.LoadMachine(e.defaultPath)
	if err != nil {
		return m, res, err
	}
	if mf == nil {
		mf = &config.Machine{}
	}
	// A shell-node link adds a folder to a machine that may already be in
	// this hub: its enrollment only creates that node (which keeps its own
	// credentials), and the membership already here stays as it is.
	if res.Harness == execnode.Name {
		if _, ok := mf.For(hub); ok {
			return m, res, nil
		}
	}
	mf.Put(m)
	return m, res, config.SaveMachine(e.defaultPath, mf)
}
