package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/builtin"
	"github.com/myco-ai/myco/internal/harness/execnode"
	"github.com/myco-ai/myco/internal/harness/machinenode"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/projectskills"
	"github.com/myco-ai/myco/internal/provider"
	"github.com/myco-ai/myco/internal/runner"
)

// spawnBinary is the executable each spawnable CLI needs on PATH.
func spawnBinary(cli string) string {
	if b := builtin.Binary(cli); b != "" {
		return b
	}
	return cli // claude, codex
}

// machineNodeHubs returns this machine's memberships that should have a
// machine node: joined with a normal link (not as an exec node), not a
// claude.ai container, and spawning not disabled by the machine's owner.
func (e *env) machineNodeHubs() (*config.Machine, []config.MachineHub, error) {
	m, err := config.LoadMachine(e.defaultPath)
	if err != nil || m == nil {
		return nil, nil, err
	}
	if m.Spawn.Disabled || e.in.Getenv("CLAUDE_CODE_REMOTE_SESSION_ID") != "" {
		return m, nil, nil
	}
	var out []config.MachineHub
	for _, h := range m.Hubs() {
		if h.Harness != execnode.Name {
			out = append(out, h)
		}
	}
	return m, out, nil
}

// ensureMachineNode enrolls this machine's machine node on hub h
// (idempotent: the same machine gets the same node back) and writes its
// runner profile.
func (e *env) ensureMachineNode(h config.MachineHub) (*api.Agent, error) {
	return e.ensureMachineNodeContext(e.in.Ctx, h)
}

func (e *env) ensureMachineNodeContext(ctx context.Context, h config.MachineHub) (*api.Agent, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	req, b := e.machineNodeRequest(h, home)
	c, err := client.New(h.Hub, h.EnrollToken)
	if err != nil {
		return nil, err
	}
	res, err := c.Enroll(ctx, req, false)
	if err != nil {
		return nil, err
	}
	if err := saveProfile(e.defaultPath, h.Hub, res.Agent.Name, res.Token, b, config.Runner{Harness: machinenode.Name, Workdir: home}); err != nil {
		return nil, err
	}
	return &res.Agent, nil
}

// machineNodeRequest is how this machine's node on h enrolls.
func (e *env) machineNodeRequest(h config.MachineHub, home string) (api.EnrollRequest, api.Binding) {
	host, user := hostname(), orDefault(osutil.UserName(e.in.Getenv), "user")
	b := api.Binding{Harness: machinenode.Name, Environment: host, Workdir: home,
		SessionID: "machine:" + host + ":" + user}
	return api.EnrollRequest{Name: domain.MachineNodeName(h.NamePrefix), Binding: b,
		DisplayName: "machine " + h.Machine,
		Description: "machine node of " + h.Machine + ": starts new agent sessions here (myco agent spawn)"}, b
}

// stillMember tells whether this machine's credentials on h still work (a
// dry run of enrolling its node), so joining again keeps that membership.
func (e *env) stillMember(ctx context.Context, h config.MachineHub) bool {
	if h.EnrollToken == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	c, err := client.New(h.Hub, h.EnrollToken)
	if err != nil {
		return false
	}
	req, _ := e.machineNodeRequest(h, home)
	_, err = c.Enroll(ctx, req, true)
	return err == nil
}

// ensureMachineNodesLogged is ensureMachineNode for `runner --all`, on every
// hub this machine joined: it reports done (true) once each node exists or
// does not apply, and retries otherwise.
func (e *env) ensureMachineNodesLogged(log *slog.Logger, done map[string]bool) bool {
	_, hubs, err := e.machineNodeHubs()
	if err != nil {
		log.Warn("reading machine.yaml failed", "err", err)
		return false
	}
	all := true
	for _, h := range hubs {
		if done[h.Hub] {
			continue
		}
		done[h.Hub] = e.ensureMachineNodeLogged(e.in.Ctx, log, h)
		all = all && done[h.Hub]
	}

	return all
}

// ensureMachineNodeLogged reports whether setup succeeded or cannot apply.
// A transient failure remains retryable and never revokes saved credentials.
func (e *env) ensureMachineNodeLogged(ctx context.Context, log *slog.Logger, h config.MachineHub) bool {
	a, err := e.ensureMachineNodeContext(ctx, h)
	if err != nil {
		if runner.IsCredentialRejected(err) {
			log.Error("这台机器的凭据已被 Hub 拒绝，可能已从 Hub 移除；如需重新加入，请使用加入链接，或运行 myco runner service uninstall", "hub", h.Hub, "err", err)
			return true
		}
		var ce *client.Error
		if errors.As(err, &ce) && (ce.Code == "permission_denied" || ce.Code == "invalid_argument") {
			log.Warn("machine node unavailable; myco agent spawn will not reach this machine", "hub", h.Hub, "err", err)
			return true
		}
		log.Warn("could not set up the machine node yet; retrying", "hub", h.Hub, "err", err)
		return false
	}
	if len(a.AllowFrom) == 0 {
		log.Warn("machine node accepts spawn requests from any agent on the hub; restrict it with: myco agent update --name "+a.Name+" --allow-from <agent>[,<agent>...]", "agent", a.Name, "hub", h.Hub)
	}
	return true
}

// saveProfile writes an agent's runner profile (~/.myco/agents/<name>.yaml),
// keeping runner settings already there. It does not touch the env's current
// config, so it is safe to call while runner --all serves other agents.
func saveProfile(defaultPath, hub, agent, token string, b api.Binding, rc config.Runner) error {
	return saveManagedProfile(defaultPath, hub, agent, token, b, rc, "")
}

func saveManagedProfile(defaultPath, hub, agent, token string, b api.Binding, rc config.Runner, forkID string) error {
	path := profilePathFor(defaultPath, hub, agent)
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if forkID != "" {
		cfg.ForkID = forkID
	}
	cfg.Hub, cfg.Agent, cfg.Token, cfg.Harness, cfg.SessionID = hub, agent, token, b.Harness, b.SessionID
	if cfg.Runner.Harness == "" {
		cfg.Runner = rc
	}
	return config.Save(path, cfg)
}

// saveTakenProfile writes the profile of a node this machine just took over
// (a handover): the new session's identity and runner settings. Settings of
// an earlier session of the same CLI here are kept, its directory is not.
func saveTakenProfile(defaultPath, hub, agent, token string, b api.Binding, rc config.Runner) error {
	path := profilePathFor(defaultPath, hub, agent)
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if cfg.Runner.Harness != rc.Harness {
		cfg.Runner = rc
	} else {
		cfg.Runner.Workdir = rc.Workdir
		if rc.Model != "" {
			cfg.Runner.Model = rc.Model
		}
	}
	cfg.Hub, cfg.Agent, cfg.Token, cfg.Harness, cfg.SessionID = hub, agent, token, b.Harness, b.SessionID
	cfg.Replaced = ""
	return config.Save(path, cfg)
}

// profilePathFor is agent's profile on hub: <agent>.yaml, or, when that file
// belongs to an agent of the same name on another hub, <agent>@<hub host>.yaml.
func profilePathFor(defaultPath, hub, agent string) string {
	path := config.ProfilePath(defaultPath, agent)
	if c, err := config.Load(path); err == nil && c.Hub != "" && !config.SameHub(c.Hub, hub) {
		return config.ProfilePath(defaultPath, agent+"@"+hubSlug(hub))
	}
	return path
}

// hubSlug is a hub URL as a file-name-safe word (config.HubSlug).
func hubSlug(hub string) string { return config.HubSlug(hub) }

// shellNameTaken: the hub has an agent of that name, or one bound to the
// session id made from it (this computer's own, from an earlier request).
func shellNameTaken(err error) bool {
	var ce *client.Error
	return errors.As(err, &ce) && (ce.Code == "conflict" ||
		ce.Code == "permission_denied" && strings.Contains(ce.Message, "is bound to agent"))
}

// machineNode builds the harness that serves this machine's machine node.
func (e *env) machineNode(hub string, me *api.Agent, c *client.Client, sh runnerShared) (harness.Harness, error) {
	mf, err := config.LoadMachine(e.defaultPath)
	if err != nil {
		return nil, err
	}
	var m *config.MachineHub
	if mf != nil {
		if h, ok := mf.For(hub); ok {
			m = &h
		}
	}
	if m == nil {
		return nil, errorf("not_configured", ExitUsage, "join this machine with a link first: curl -fsSL <link> | bash",
			"machine node %s needs this machine's credentials (~/.myco/machine.yaml)", me.Name)
	}
	if mf.Spawn.Disabled {
		return nil, errorf("permission_denied", ExitPermission, "set spawn.disabled: false in ~/.myco/machine.yaml to allow it",
			"spawning is disabled on this machine")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	maxAccess, err := harness.ParseAccess(mf.Spawn.MaxAccess)
	if err != nil {
		return nil, errorf("invalid_config", ExitUsage, "spawn.max_access must be readonly, workspace or full", "~/.myco/machine.yaml: %v", err)
	}
	host := hostname()
	// Read what this computer has ahead of the first ask (the App asks when
	// adding an agent opens).
	console.PrewarmMachineInventory(home, m.Hub)
	node := &machinenode.Node{
		Hub: m.Hub, Machine: m.Machine, Prefix: m.NamePrefix, NodeName: me.Name,
		Policy: machinenode.Policy{Home: home, Dirs: mf.Spawn.Dirs, MaxAccess: maxAccess},
		LoadPolicy: func() (machinenode.Policy, error) {
			mf, err := config.LoadMachine(e.defaultPath)
			if err != nil || mf == nil {
				return machinenode.Policy{}, errors.New("cannot read machine.yaml")
			}
			a, err := harness.ParseAccess(mf.Spawn.MaxAccess)
			if err != nil {
				return machinenode.Policy{}, err
			}
			return machinenode.Policy{Home: home, Dirs: mf.Spawn.Dirs, MaxAccess: a}, nil
		},
		Senders: me.AllowFrom, CurrentSenders: cachedAllowFrom(e.in.Ctx, c, 30*time.Second),
		Deps: machinenode.Deps{
			MCP: func(ctx context.Context, d api.MCPDefinition, in api.MCPMachineRequest) (*api.MCPMachineResult, error) {
				current, e := c.Me(ctx)
				if e != nil || !processOwnerCurrent(current, me) {
					return nil, errors.New("machine ownership changed")
				}
				manager := localMCPManager()
				manager.Observe(hub, func(st mcp.Status) { reportMCPResult(c, &api.MCPMachineResult{Name: st.Name, Status: st.Status}) })
				out, e := mcpControl(ctx, manager, hub, d, in)
				if e == nil {
					reportMCPResult(c, out)
				}
				return out, e
			},
			StopProcess: func(ctx context.Context, ref string) (*api.MachineProcess, error) {
				if sh.processes == nil {
					return nil, fmt.Errorf("process monitoring unavailable")
				}
				current, err := c.Me(ctx)
				if err != nil {
					return nil, err
				}
				if !processOwnerCurrent(current, me) {
					return nil, fmt.Errorf("machine ownership changed")
				}
				agent, err := sh.processes.AgentFor(hub, me.OwnerID, ref)
				if err != nil {
					return nil, err
				}
				target, err := c.GetAgent(ctx, agent)
				if err != nil {
					return nil, err
				}
				if target.OwnerID != me.OwnerID || target.MachineID != current.MachineID {
					return nil, fmt.Errorf("agent ownership or machine changed")
				}
				p, err := sh.processes.Terminate(ctx, hub, me.OwnerID, ref)
				return &p, err
			},
			NewHarness: func(cli string, opts harness.Options) (harness.Harness, error) { return sh.registry.New(cli, opts) },
			Installed: func(cli string) bool {
				_, err := exec.LookPath(spawnBinary(cli))
				return err == nil
			},
			Enroll: func(ctx context.Context, p machinenode.Plan, sr api.SpawnRequest, sessionID string) (string, error) {
				token := m.EnrollToken
				b := api.Binding{Harness: p.CLI, SessionID: sessionID, Environment: host, Workdir: p.Workdir}
				if p.CLI == machinenode.ExecCLI {
					// A shell node joins with the one-use exec token the hub
					// made for this request; it carries the allowed senders.
					token = sr.EnrollToken
					b.SessionID = "exec:" + host + ":" + orDefault(osutil.UserName(e.in.Getenv), "user") + ":" + p.Name
				}
				mc, err := client.New(m.Hub, token)
				if err != nil {
					return "", err
				}
				res, err := mc.Enroll(ctx, api.EnrollRequest{Name: p.Name, DisplayName: sr.DisplayName, Description: sr.Description,
					Labels: sr.Labels, Binding: b}, false)
				// That folder has a shell node already, perhaps one the asker
				// cannot see: this is another, with its own allowed senders.
				// (A refused try leaves the one-use token unused.)
				for i, session := 2, b.SessionID; p.CLI == machinenode.ExecCLI && i < 10 && shellNameTaken(err); i++ {
					b.SessionID = fmt.Sprintf("%s-%d", session, i)
					res, err = mc.Enroll(ctx, api.EnrollRequest{Name: fmt.Sprintf("%s-%d", p.Name, i), DisplayName: sr.DisplayName, Description: sr.Description,
						Labels: sr.Labels, Binding: b}, false)
				}
				if err != nil {
					return "", err
				}
				// The first turn ran with the machine node's env_file (provider
				// settings such as ANTHROPIC_BASE_URL / ANTHROPIC_API_KEY, captured
				// with `myco runner env capture --agent <machine node>`); later
				// turns need the same, or the session cannot log in.
				rc := config.Runner{Harness: p.CLI, Workdir: p.Workdir, Access: string(p.Access), Model: sr.Model,
					EnvFile: machineEnvFile(e.defaultPath, me.Name), Provider: machineProvider(e.defaultPath, me.Name, p.CLI), InitialContext: p.InitialContext}
				if p.CLI == machinenode.ExecCLI {
					rc = config.Runner{Harness: p.CLI, Workdir: p.Workdir}
				}
				if len(p.ProviderVars) > 0 {
					// A provider sent sealed for this machine (i115): the new
					// agent's own env file, with what the machine's has besides.
					// The key is its sealer's: only an agent of theirs takes it.
					if p.ProviderOwner != "" && res.Agent.OwnerID != p.ProviderOwner {
						return "", errors.New("the new agent does not belong to whoever sent its provider, so the provider is not given to it; join this computer again with its owner's link")
					}
					file, err := spawnedEnvFile(e.defaultPath, res.Agent.Name, rc.EnvFile, p.ProviderVars)
					if err != nil {
						return "", err
					}
					rc.EnvFile, rc.Provider, rc.ProviderApplied, rc.ProviderOwner = file, "", p.ProviderID, providerOwnerKey(res.Agent.OwnerID)
				}
				forkID, _ := ctx.Value(managedForkKey{}).(string)
				if err := saveManagedProfile(e.defaultPath, m.Hub, res.Agent.Name, res.Token, b, rc, forkID); err != nil {
					return "", err
				}
				markSpawnedRun(e.defaultPath, res.Agent.Name, b.SessionID, p.CLI)
				if effort := strings.TrimSpace(sr.Effort); effort != "" && p.CLI != machinenode.ExecCLI {
					// The effort is a run setting, kept by the hub (as the
					// App's model picker sets it): set as the new agent.
					ac, err := client.New(m.Hub, res.Token)
					if err == nil {
						_, err = ac.SetRunSettings(ctx, "", api.RunSettings{Model: sr.Model, Effort: effort})
					}
					if err != nil {
						return "", fmt.Errorf("%s joined, but setting its effort to %s failed: %v (set it in the App)", res.Agent.Name, effort, err)
					}
				}
				return res.Agent.Name, nil
			},
			TakeOver: func(ctx context.Context, p machinenode.Plan, sr api.SpawnRequest, sessionID string) (string, error) {
				b := api.Binding{Harness: p.CLI, SessionID: sessionID, Environment: host, Workdir: p.Workdir}
				tc, err := client.New(m.Hub, "")
				if err != nil {
					return "", err
				}
				res, err := tc.TakeOver(ctx, api.TakeOverRequest{Token: sr.TakeOver, Binding: b})
				if err != nil {
					return "", err
				}
				rc := config.Runner{Harness: p.CLI, Workdir: p.Workdir, Access: string(p.Access), Model: sr.Model,
					EnvFile: machineEnvFile(e.defaultPath, me.Name), Provider: machineProvider(e.defaultPath, me.Name, p.CLI)}
				if err := saveTakenProfile(e.defaultPath, m.Hub, res.Agent.Name, res.Token, b, rc); err != nil {
					return "", err
				}
				markSpawnedRun(e.defaultPath, res.Agent.Name, sessionID, p.CLI)
				return res.Agent.Name, nil
			},
			SealedProvider: func(ctx context.Context, cli, sender string, p api.EncryptedProvider) (map[string]string, *harness.ProviderSettings, string, error) {
				owner, err := providerSenderOK(ctx, c, sender, p.From, e.acceptedOwnerID(m.Hub))
				if err != nil {
					return nil, nil, "", err
				}
				raw, err := c.OpenProvider(ctx, p)
				if err != nil {
					return nil, nil, "", errors.New("cannot decrypt it")
				}
				var man provider.Manual
				if json.Unmarshal(raw, &man) != nil || man.Validate(cli) != nil {
					return nil, nil, "", errors.New("its settings are not valid for " + cli)
				}
				vars := man.Variables(cli)
				ps, _, _ := providerFromVars(cli, vars)
				return vars, ps, owner, nil
			},
			HubProvider: func(ctx context.Context, cli, sender, grant string) (map[string]string, *harness.ProviderSettings, string, error) {
				return hubProvider(ctx, c, cli, sender, grant, e.acceptedOwnerID(m.Hub))
			},
			ProviderFor: func(cli string) *harness.ProviderSettings {
				cfg, err := config.Load(config.ProfilePath(e.defaultPath, me.Name))
				if err != nil {
					return nil
				}
				ref := cfg.Runner.Provider
				if cli != "claude" {
					ref = "" // a pinned provider is Claude's (set in the App)
				}
				return resolveProvider(cli, ref, cfg.Runner.EnvFile).settings
			},
			Machine: func(ctx context.Context) ([]api.MachineAI, []api.MachineSession) {
				return console.MachineInventoryCached(ctx, home, m.Hub)
			},
			Spawned: func() {
				// A session joined or started: the next ask reads again.
				console.ForgetMachineInventory(home, m.Hub)
				if sh.rescan != nil {
					select {
					case sh.rescan <- struct{}{}:
					default:
					}
				}
			},
			// The console asks this machine to bring myco up to date.
			Upgrade: e.upgradeThisMachine,
			// Its owner reads the background runner's log (the App's console).
			RunnerLog: func() string { return filepath.Join(config.Dir(e.defaultPath), "runner.log") },
			// How many agent CLIs run at once here (runner start --all).
			Concurrency:    sh.limit.viewFunc(),
			SetConcurrency: sh.limit.setFunc(),
			OwnerCheck: func(ctx context.Context) error {
				return e.ownerAccepted(ctx, c, m.Hub)
			},
			// Installing an AI here for its owner, with our own command.
			InstallAI: func(ctx context.Context, cli string, start bool) (*api.MachineAIInstall, error) {
				l := &console.Local{Home: home, ShellPath: console.LoginShellPath}
				if !start {
					return l.AIInstallStatus(cli), nil
				}
				return l.InstallAI(cli)
			},
			SkillConsent: func(ctx context.Context, consent *api.ProjectSkillComputerConsent) error {
				if consent.Owner == "" || consent.Owner != e.acceptedOwnerID(m.Hub) {
					return errors.New("computer owner changed")
				}
				if err := projectskills.Approve(config.Dir(e.defaultPath), m.Hub, *consent); err != nil {
					return err
				}
				if consent.Allow {
					saved, err := projectskills.LoadConsent(config.Dir(e.defaultPath), m.Hub, consent.Project, consent.SHA256)
					if err != nil {
						return err
					}
					*consent = saved
				}
				return nil
			},
			SetDirs: func(add []string) (api.MachineDirsChange, error) {
				ch, err := config.SetSpawnDirs(e.defaultPath, home, add, nil)
				return api.MachineDirsChange{Dirs: ch.Dirs, Changed: ch.Changed, AlreadyAllowed: ch.Covered}, err
			},
			// Another workspace of this server: the same machine joins it
			// (its machine node there is served at the runner's next scan,
			// asked for right away).
			JoinHub: func(ctx context.Context, hub, tok string) (string, error) {
				// Look before joining: a shell node link is not for this.
				if c, err := client.New(hub, tok); err != nil {
					return "", err
				} else if peek, err := c.Join(ctx, m.Machine, true); err != nil {
					return "", err
				} else if peek.Harness == machinenode.ExecCLI {
					return "", errors.New("that is a shell node link; add shell nodes from the app instead")
				}
				nm, err := e.joinHubForHub(ctx, hub, tok, m.Machine)
				if err != nil {
					return "", err
				}
				node := ""
				if a, err := e.ensureMachineNode(nm); err == nil && a != nil {
					node = string(a.Name)
				}
				if sh.rescan != nil {
					select {
					case sh.rescan <- struct{}{}:
					default:
					}
				}
				return node, nil
			},
		},
	}
	if sh.forkWorkers != nil {
		node.Deps.ManagedFork = func(ctx context.Context, req harness.Request, id string, retire bool) (api.SpawnResult, error) {
			return e.managedMachineFork(ctx, node, c, m.Hub, sh, req, id, retire)
		}
	}
	return node, nil
}

// machineProvider is the cc-switch provider pinned on the machine node (for
// Claude Code, set in the App), which spawned Claude sessions keep.
func machineProvider(defaultPath, machineNode, cli string) string {
	if cli != "claude" {
		return ""
	}
	cfg, err := config.Load(config.ProfilePath(defaultPath, machineNode))
	if err != nil {
		return ""
	}
	return cfg.Runner.Provider
}

// machineEnvFile is the machine node's runner.env_file, which spawned
// sessions inherit ("" if it has none).
func machineEnvFile(defaultPath, machineNode string) string {
	cfg, err := config.Load(config.ProfilePath(defaultPath, machineNode))
	if err != nil {
		return ""
	}
	return cfg.Runner.EnvFile
}

// markSpawnedRun tells the new agent's runner that the session's last write
// was myco's own (this computer's first turn made it): otherwise its first
// task found the transcript "changed by someone else" moments ago, waited,
// and the App showed the session as in use elsewhere.
func markSpawnedRun(defaultPath, agent, sessionID, cli string) {
	if sessionID == "" || cli == machinenode.ExecCLI {
		return
	}
	_ = runner.MarkOwnRun(runnerStatePath(defaultPath, agent), sessionID, time.Now())
}

// runnerStatePath is where an agent's runner keeps its state.
func runnerStatePath(defaultPath, agent string) string {
	return filepath.Join(config.Dir(defaultPath), "state", agent+".json")
}

// spawnedEnvFile writes a new agent's env file: the machine node's (its
// proxy and the like) with the provider variables sent for this agent over
// it. Private (0600); the key is never printed.
func spawnedEnvFile(defaultPath, agent, machineFile string, vars map[string]string) (string, error) {
	profile := config.ProfilePath(defaultPath, agent)
	file := filepath.Join(filepath.Dir(filepath.Dir(profile)), "env", filepath.Base(profile)+".env")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	if machineFile != "" {
		if b, err := os.ReadFile(machineFile); err == nil {
			if err := os.WriteFile(file, b, 0o600); err != nil {
				return "", err
			}
		}
	}
	if err := provider.WriteEnv(file, agent, vars); err != nil {
		return "", errors.New("cannot save the new agent's provider settings")
	}
	return file, nil
}

// hubProvider fetches, with a spawn's grant, the provider the hub keeps for
// the new agent (i119). Only a request the hub sent carries a grant: one
// from anyone else is refused before the grant is used (it would be spent,
// and the request denied, for nothing). The settings are then taken only
// when this computer's owner set them, as a sealed one.
func hubProvider(ctx context.Context, c *client.Client, cli, sender, grant, accepted string) (map[string]string, *harness.ProviderSettings, string, error) {
	if sender != machinenode.AdminSender {
		return nil, nil, "", errors.New("a provider the hub keeps comes only with a request the hub sent")
	}
	got, err := c.ProviderMaterial(ctx, "", grant)
	if err != nil {
		return nil, nil, "", errors.New("it could not be fetched from the hub")
	}
	owner, err := providerSenderOK(ctx, c, sender, got.From, accepted)
	if err != nil {
		return nil, nil, "", err
	}
	man := provider.Manual{BaseURL: got.BaseURL, APIKey: got.APIKey, Model: got.Model, WireAPI: got.WireAPI, SmallModel: got.SmallModel}
	if man.Validate(cli) != nil {
		return nil, nil, "", errors.New("its settings are not valid for " + cli)
	}
	vars := man.Variables(cli)
	ps, _, _ := providerFromVars(cli, vars)
	return vars, ps, owner, nil
}

// providerSenderOK: a provider sealed for this computer is taken only from
// its owner (the one it accepted, when it accepted one: accepted) (a person's device, "@console:<owner>"), sent by them, or by the
// hub for them ("@admin": the hub checked it was the computer's owner at
// one of their devices). An agent, or anyone sealing for another, is
// refused: it could point the new agent, and all it is given, elsewhere.
// It returns the member id of whoever sealed it ("" when the computer has
// no owner on record).
func providerSenderOK(ctx context.Context, c *client.Client, sender, sealedBy, accepted string) (string, error) {
	owner, ok := strings.CutPrefix(sealedBy, "@console:")
	if !ok || owner == "" {
		return "", errors.New("it was not sealed by a person")
	}
	if sender != machinenode.AdminSender && sender != sealedBy {
		return "", errors.New("it was not sent by whoever sealed it")
	}
	me, err := c.Me(ctx)
	if err != nil {
		return "", errors.New("this computer's owner could not be checked")
	}
	if accepted != "" {
		// The owner this computer accepted (by member id), as the hub names
		// it now: not the machine node's owner, which an administrator can
		// change on the hub.
		if me.MachineOwnerID == nil || *me.MachineOwnerID != accepted || me.MachineOwnerUnconfirmed || me.MachineOwner == "" {
			return "", errors.New("the hub does not name the owner this computer accepted as its owner; whoever uses it runs myco machine owner show there")
		}
		if owner != me.MachineOwner {
			return "", errors.New("it was not sealed by the owner this computer accepted")
		}
		return accepted, nil
	}
	if me.Owner == "" {
		// No owner on record: only through the hub, which checked that the
		// sender owns the hub.
		if sender != machinenode.AdminSender {
			return "", errors.New("this computer has no owner on record to check it against")
		}
		return "", nil
	}
	if owner != me.Owner {
		return "", errors.New("it was not sealed by this computer's owner")
	}
	return me.OwnerID, nil
}

// acceptedOwnerID is the member id this computer accepted as its owner on
// hub ("" when none or unreadable).
func (e *env) acceptedOwnerID(hub string) string {
	a, ok, err := config.LoadAcceptedOwner(e.defaultPath, hub)
	if err != nil || !ok {
		return ""
	}
	return a.OwnerID
}

// A machine can be transferred independently of its nodes. Unknown ownership on
// an older Hub must never authorize a destructive process operation.
func processOwnerCurrent(current, expected *api.Agent) bool {
	return current != nil && expected != nil && current.MachineOwnerID != nil && !current.MachineOwnerUnconfirmed &&
		*current.MachineOwnerID == expected.OwnerID && current.OwnerID == expected.OwnerID &&
		current.MachineID != "" && (expected.MachineID == "" || current.MachineID == expected.MachineID)
}

// ownerAccepted: owner-only changes asked through the hub (allowing
// folders, the limit, MCP sign-in) are taken only for the owner this
// computer accepted on that hub, by a person's action here (joining with
// a link, or myco machine owner confirm), and only while the hub names
// that owner, confirmed. An administrator's transfer on the hub, or a hub
// this computer joined at another hub's request, is not enough.
func (e *env) ownerAccepted(ctx context.Context, c *client.Client, hub string) error {
	me, err := c.Me(ctx)
	if err != nil {
		return errors.New("this computer's owner could not be checked")
	}
	pin, ok, err := config.LoadAcceptedOwner(e.defaultPath, hub)
	if err != nil {
		return errors.New("the owner this computer accepted could not be read")
	}
	if !ok {
		pin.OwnerID = ""
	}
	return ownerCheck(me, pin.OwnerID)
}

// ownerCheck compares the hub's view of this computer's owner (me, from
// its machine node's /v1/me) with pinned, the owner the computer accepted
// ("" = none). The refusal says what to run on the computer.
func ownerCheck(me *api.Agent, pinned string) error {
	if me == nil || me.MachineOwnerID == nil {
		return errors.New("the hub does not say who owns this computer (upgrade the hub), so owner-only changes are made on the computer itself")
	}
	owner := *me.MachineOwnerID
	if owner == "" {
		return errors.New("nobody owns this computer on the hub, so owner-only changes are made on the computer itself")
	}
	who := owner
	if me.MachineOwner != "" {
		who = me.MachineOwner + " (" + owner + ")"
	}
	run := "myco machine owner confirm --owner " + owner
	switch {
	case me.MachineOwnerUnconfirmed:
		return fmt.Errorf("the hub's owner of this computer, %s, was assigned by an administrator and this computer has not confirmed them; to accept them, run on this computer: %s", who, run)
	case pinned == "":
		return fmt.Errorf("this computer has not accepted an owner for this hub yet; to accept %s, run on this computer: %s", who, run)
	case pinned != owner:
		return fmt.Errorf("the hub names %s as this computer's owner, not the owner it accepted (%s); to accept them, run on this computer: %s", who, pinned, run)
	}
	return nil
}

// joinHubForHub joins hub with link token tok at a hub's request (spawn
// with join_link), not by a person here: this computer accepts no owner
// there, whatever the link says, until someone confirms one on it (myco
// machine owner confirm). spawn.dirs are this computer's, for every hub, so
// another workspace must not get to widen them by being joined remotely.
//
// Only a hub this computer was not in yet is affected: asking it to join a
// hub it already belongs to keeps the owner a person accepted there.
func (e *env) joinHubForHub(ctx context.Context, hub, tok, machine string) (config.MachineHub, error) {
	member := false
	if mf, err := config.LoadMachine(e.defaultPath); err == nil && mf != nil {
		_, member = mf.For(hub)
	}
	nm, _, err := e.joinHubAs(ctx, hub, tok, machine)
	if err != nil || member {
		return nm, err
	}
	return nm, config.SetAcceptedOwner(e.defaultPath, nm.Hub, "", "")
}
