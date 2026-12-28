// Package machinenode is the "machine" harness: one node per joined machine,
// served by that machine's runner without a model. Its only job is to start
// new agent sessions there on request (`myco agent spawn`): it checks the
// request against the machine's local policy, enrolls a pending session in the
// requested directory with the machine's
// own credentials and writes its runner profile.
//
// Security (checked here, on the machine, whatever the hub says):
//   - senders: the node's allow_from (inherited from the join link); empty
//     means any agent on the hub, as for any other agent;
//   - directories: only inside the policy's roots (default: home), after
//     resolving symlinks, and never inside a credentials directory;
//   - access: capped by the policy (default cap: workspace); "full" only when
//     the machine's owner set max_access: full locally.
package machinenode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/osutil"
)

// Name is the harness name of machine nodes.
const Name = "machine"

// SpawnableCLIs are the agent CLIs a machine node can start (they all keep
// sessions, so the new agent resumes the same conversation every time).
var SpawnableCLIs = []string{"claude", "codex", "pi", "kiro", "cursor", "gemini", "opencode",
	"qoder", "qwen", "kimi", "goose", "copilot", "auggie", "codebuddy", "kilo", "cline", "grok", "antigravity", "atomcode"}

// ExecCLI adds a shell node (harness exec): each message from its allowed
// senders is a command run in its folder. It has no session.
const ExecCLI = "exec"

// credentialDirs are never valid working directories for a spawned session.
var credentialDirs = osutil.CredentialDirs

// Policy is the machine's local spawn policy (machine.yaml).
type Policy struct {
	// Home expands "~" (the runner user's home directory).
	Home string
	// Dirs are allowed roots; empty = Home.
	Dirs []string
	// MaxAccess caps spawned sessions; "" = workspace.
	MaxAccess harness.Access
}

// Plan is a request that passed the policy.
type Plan struct {
	CLI, Name, Workdir string
	Access             harness.Access
	// ProviderVars, from a provider sealed for this node (i115), go to the
	// new agent's env file; ProviderID is that delivery's id.
	ProviderVars map[string]string `json:"-"`
	ProviderID   string            `json:"-"`
	// ProviderOwner is the member (id) who sealed or set that provider:
	// the key is theirs, so only an agent of theirs is given it.
	ProviderOwner string `json:"-"`
	// InitialContext stays in the private local profile, never the binding.
	InitialContext string `json:"-"`
}

// Deps are the effects a spawn needs, injected by the CLI layer.
type Deps struct {
	SkillConsent func(context.Context, *api.ProjectSkillComputerConsent) error
	MCP          func(context.Context, api.MCPDefinition, api.MCPMachineRequest) (*api.MCPMachineResult, error)
	ManagedFork  func(context.Context, harness.Request, string, bool) (api.SpawnResult, error)
	// SealedProvider opens a provider sealed for this node with a spawn
	// request from sender (i115): the variables for the new agent's env file
	// and the settings its first turn runs with. It refuses one not sealed by
	// this computer's owner, or not sent by them (or by the hub for them).
	// owner is the member id of whoever sealed it ("" when the computer
	// has no owner on record). Nil: not offered.
	SealedProvider func(ctx context.Context, cli, sender string, p api.EncryptedProvider) (vars map[string]string, ps *harness.ProviderSettings, owner string, err error)
	// HubProvider fetches, with a spawn request's one-use grant, the
	// provider the hub keeps for the new agent (i119), as SealedProvider.
	HubProvider func(ctx context.Context, cli, sender, grant string) (vars map[string]string, ps *harness.ProviderSettings, owner string, err error)
	StopProcess func(context.Context, string) (*api.MachineProcess, error)
	// RunnerLog is where this machine's background runner writes its log
	// (runner.log in its myco directory). Empty or nil: not offered.
	RunnerLog func() string
	// ProviderFor is how a session of cli started here signs in (the
	// machine node's pinned provider or env-file API settings); nil: none.
	ProviderFor func(cli string) *harness.ProviderSettings
	// NewHarness builds the agent CLI harness for the first turn.
	NewHarness func(cli string, opts harness.Options) (harness.Harness, error)
	// Installed reports whether the CLI can run here (its binary is found).
	Installed func(cli string) bool
	// Enroll registers the new session with the machine's credentials and
	// writes its runner profile; it returns the agent's final name.
	Enroll func(ctx context.Context, p Plan, req api.SpawnRequest, sessionID string) (string, error)
	// TakeOver binds the new session to an existing node with a take-over
	// link token (a handover) instead of enrolling a new agent, and writes
	// its runner profile; it returns the node's name. Nil: not offered.
	TakeOver func(ctx context.Context, p Plan, req api.SpawnRequest, sessionID string) (string, error)
	// Spawned is called after a successful spawn (the runner starts serving
	// the new profile right away instead of at its next scan).
	Spawned func()
	// JoinHub adds this machine to the hub (workspace) of a join link,
	// already checked to be on this node's server; it returns the machine
	// node there ("" if none). Nil: joining is not offered.
	JoinHub func(ctx context.Context, hub, token string) (string, error)
	// Upgrade brings this machine's myco to version ("" = latest) and has
	// its runner restart onto it shortly after the answer is sent. Nil:
	// upgrading is not offered.
	Upgrade func(ctx context.Context, version string) (api.MachineUpgrade, error)
	// Concurrency is how many agent CLIs this machine's runner runs at
	// once, and SetConcurrency changes it (machine.yaml's
	// runner.max_concurrent, applied at once). Nil: not offered (a runner
	// serving one agent).
	Concurrency    func() *api.MachineConcurrency
	SetConcurrency func(n int) (*api.MachineConcurrency, error)
	// InstallAI starts installing an agent CLI here with its official
	// install command (start), or tells the last install's progress. Nil:
	// not offered.
	InstallAI func(ctx context.Context, cli string, start bool) (*api.MachineAIInstall, error)
	// SetDirs adds validated, existing folders to this computer's scope.
	SetDirs func(add []string) (api.MachineDirsChange, error)
	// OwnerCheck checks, before an owner-only change asked through the hub
	// (allowing folders, changing the limit, MCP sign-in), that the hub's
	// owner of this computer is the one the computer itself accepted, not
	// only an administrator's transfer on the hub. Nil: those changes are
	// refused.
	OwnerCheck func(ctx context.Context) error
	// Machine fills in the agent CLIs and the recent sessions on this
	// machine for an info request (api.InfoCLI). Nil: they are left empty.
	Machine func(ctx context.Context) (ais []api.MachineAI, sessions []api.MachineSession)
}

// Node is a machine node.
type Node struct {
	Hub     string // the hub this node is on (join links must be on its server)
	Machine string // machine name, e.g. "wsl"
	Prefix  string // agent name prefix of this machine, e.g. "wsl-"
	// NodeName is this node's own name on the hub. The hub makes a shell
	// node's one-use token for the prefix in that name, which can differ
	// from Prefix (machine.yaml) after a computer has joined again.
	NodeName string
	Policy   Policy
	Deps     Deps
	// Senders / CurrentSenders: the node's allow_from (CurrentSenders
	// re-reads it from the hub so an admin's change applies without restart).
	Senders        []string
	CurrentSenders func() ([]string, error)
	// FirstTurnTimeout bounds take-over initialization (default 5m).
	FirstTurnTimeout time.Duration
	// LoadPolicy, if set, re-reads the local policy before every request,
	// so a change to machine.yaml (e.g. allowing shell nodes from the app)
	// applies without restarting the runner. Policy is used if it fails.
	LoadPolicy func() (Policy, error)
}

func (n *Node) Name() string       { return Name }
func (n *Node) ExecutesBody() bool { return true }

// Run handles one spawn request. Refusals and failures are results, not
// errors: the sender always gets a SpawnResult back.
func (n *Node) Run(ctx context.Context, req harness.Request) (harness.Result, error) {
	res := n.spawn(ctx, req)
	b, err := json.Marshal(res)
	if err != nil {
		return harness.Result{}, err
	}
	return harness.Result{Output: string(b)}, nil
}

func (n *Node) spawn(ctx context.Context, req harness.Request) api.SpawnResult {
	// A project with a terminal on this computer lets its agents start
	// sessions here, in that terminal's folder: the hub checked both and
	// says so on the message. The rules below still apply.
	if !n.senderAllowed(req.From) && !strings.HasPrefix(req.GrantedBy, "project:") {
		return denied("sender %q may not start sessions on machine %s (not in the machine node's allow_from)", req.From, n.Machine)
	}
	var sr api.SpawnRequest
	if err := json.Unmarshal([]byte(req.Body), &sr); err != nil {
		return denied("the task body must be a spawn request (JSON), as sent by `myco agent spawn`: %v", err)
	}

	if sr.CLI == api.ProjectSkillConsentCLI {
		if req.From != AdminSender || sr.SkillConsent == nil || n.Deps.SkillConsent == nil {
			return denied("upgrade this computer to approve project skills as its owner")
		}
		if err := n.ownerCheck(ctx); err != nil {
			return denied("computer owner confirmation required")
		}
		if err := n.Deps.SkillConsent(ctx, sr.SkillConsent); err != nil {
			return denied("project skill computer approval failed")
		}
		return api.SpawnResult{CLI: api.ProjectSkillConsentCLI, SkillConsent: sr.SkillConsent}
	}
	if sr.CLI == api.MCPCLI {
		if req.From != AdminSender || sr.MCP == nil || sr.MCPDefinition == nil || n.Deps.MCP == nil {
			return denied("only the computer owner can manage MCP credentials")
		}
		if sr.MCPDefinition.Name != sr.MCP.Name || sr.MCPDefinition.Validate(false) != nil {
			return denied("invalid MCP operation")
		}
		switch sr.MCP.Action {
		case "test", "status":
		default: // signing in or out changes credentials shared on this computer
			if err := n.ownerCheck(ctx); err != nil {
				return denied("%s", err.Error())
			}
		}
		result, err := n.Deps.MCP(ctx, *sr.MCPDefinition, *sr.MCP)
		if err != nil {
			return denied("MCP operation failed; check the target computer's sign-in")
		}
		return api.SpawnResult{CLI: api.MCPCLI, MCP: result}
	}
	if sr.CLI == ManagedForkCLI || sr.CLI == ManagedRetireCLI {
		var ctl struct {
			ForkID string `json:"fork_id"`
		}
		_ = json.Unmarshal([]byte(req.Body), &ctl)
		return n.managedFork(ctx, req, ctl.ForkID, sr.CLI == ManagedRetireCLI)
	}
	if strings.TrimSpace(sr.CLI) == api.StopProcessCLI {
		if req.From != AdminSender {
			return denied("only the machine owner or workspace administrator may end processes")
		}
		if n.Deps.StopProcess == nil {
			return denied("this runner does not support process termination")
		}
		stopped, err := n.Deps.StopProcess(ctx, sr.ProcessRef)
		if err != nil {
			return denied("process termination refused: %v", err)
		}
		return api.SpawnResult{CLI: api.StopProcessCLI, StoppedProcess: stopped}
	}
	if sr.JoinLink != "" {
		return n.join(ctx, sr.JoinLink)
	}
	if n.LoadPolicy != nil {
		if p, err := n.LoadPolicy(); err == nil {
			n.Policy = p // one request at a time per node: no concurrent reader
		}
	}
	if strings.TrimSpace(sr.CLI) == api.UpgradeCLI {
		// Only the hub's administrator (the console): it replaces myco
		// and restarts the runner of everything on this machine.
		if req.From != AdminSender {
			return denied("only the workspace's administrator can upgrade machine %s", n.Machine)
		}
		if n.Deps.Upgrade == nil {
			return denied("this machine cannot upgrade itself; run myco upgrade on it")
		}
		up, err := n.Deps.Upgrade(ctx, strings.TrimSpace(sr.Version))
		if err != nil {
			return api.SpawnResult{CLI: api.UpgradeCLI, Error: "upgrading myco failed: " + err.Error()}
		}
		b, _ := json.Marshal(up)
		return api.SpawnResult{CLI: api.UpgradeCLI, Upgrade: &up, Reply: string(b)}
	}
	if strings.TrimSpace(sr.CLI) == api.ConcurrencyCLI {
		return n.concurrency(ctx, req, sr.MaxConcurrent)
	}
	if strings.TrimSpace(sr.CLI) == api.DirsCLI {
		return n.allowDirs(ctx, req, sr.DirsAdd)
	}
	if c := strings.TrimSpace(sr.CLI); c == api.FilesCLI || c == api.FileReadCLI || c == api.FileThumbsCLI {
		return n.files(ctx, req, sr)
	}
	if strings.TrimSpace(sr.CLI) == api.LogCLI {
		return n.runnerLog(ctx, req)
	}
	if c := strings.TrimSpace(sr.CLI); c == api.AIInstallCLI || c == api.AIInstallStatusCLI {
		return n.installAI(ctx, req, c, strings.TrimSpace(sr.Target))
	}
	if strings.TrimSpace(sr.CLI) == api.InfoCLI {
		info := n.info(ctx)
		// Also as text in Reply: hubs older than Info re-encode the result
		// and keep only the fields they know.
		b, _ := json.Marshal(info)
		return api.SpawnResult{CLI: api.InfoCLI, Info: info, Reply: string(b)}
	}
	plan, err := n.Check(sr)
	if err != nil {
		return denied("%v", err)
	}
	if plan.CLI == ExecCLI { // no session to start: join with the hub's exec token
		name, err := n.Deps.Enroll(ctx, plan, sr, "")
		if err != nil {
			return failed(plan, "joining the shell node failed: %v", err)
		}
		if n.Deps.Spawned != nil {
			n.Deps.Spawned()
		}
		return api.SpawnResult{Agent: name, CLI: plan.CLI, Workdir: plan.Workdir, Access: string(plan.Access)}
	}
	if n.Deps.Installed != nil && !n.Deps.Installed(plan.CLI) {
		return denied("%s is not installed on machine %s", plan.CLI, n.Machine)
	}
	h, err := n.Deps.NewHarness(plan.CLI, harness.Options{Access: plan.Access, Model: sr.Model})
	if err != nil {
		return failed(plan, "cannot prepare %s: %v", plan.CLI, err)
	}
	// The machine's own sign-in, or the provider sent sealed for this node.
	prov := n.providerFor(plan.CLI, req.Provider)
	if sr.ProviderEncrypted != nil {
		if n.Deps.SealedProvider == nil {
			return denied("machine %s cannot take a provider sent with the request; update myco there", n.Machine)
		}
		vars, ps, owner, err := n.Deps.SealedProvider(ctx, plan.CLI, req.From, *sr.ProviderEncrypted)
		if err != nil {
			return denied("the provider sent with the request is not taken here: %v", err)
		}
		plan.ProviderVars, plan.ProviderID, plan.ProviderOwner, prov = vars, sr.ProviderEncrypted.ID, owner, ps
	} else if sr.ProviderGrant != "" {
		if n.Deps.HubProvider == nil {
			return denied("machine %s cannot take a provider the hub keeps; update myco there", n.Machine)
		}
		vars, ps, owner, err := n.Deps.HubProvider(ctx, plan.CLI, req.From, sr.ProviderGrant)
		if err != nil {
			return denied("the provider sent with the request is not taken here: %v", err)
		}
		plan.ProviderVars, plan.ProviderID, plan.ProviderOwner, prov = vars, sr.ProviderGrant, owner, ps
	}
	if sr.TakeOver != "" {
		return n.takeOver(ctx, h, plan, sr, harness.WithoutCredentials(req.Env), prov)
	}
	if _, ok := h.(harness.Forker); sr.ForkFrom != "" && !ok {
		return denied("%v", harness.ErrForkUnsupported)
	}
	if harness.IsNewSession(sr.ForkFrom) {
		return denied("the source has no native session yet; send its first task before copying it")
	}
	if sr.ForkFrom != "" {
		if checker, ok := h.(harness.ForkChecker); ok {
			source := sr.ForkFrom
			if inner, copy := harness.ForkSource(source); copy {
				source = inner
			}
			if err := checker.CheckFork(ctx, harness.Request{SessionID: source, Fork: true, Workdir: plan.Workdir, Access: plan.Access, Env: harness.WithoutCredentials(req.Env), Provider: prov, Model: sr.Model}); err != nil {
				return denied("copying is unavailable: %v", err)
			}
		}
	}

	if sr.ForkFrom != "" {
		// A copy joins at once; its first task makes the copy (one turn on
		// the copied context instead of two). Copying a copy that has not
		// run yet copies its source.
		src := sr.ForkFrom
		if inner, ok := harness.ForkSource(src); ok {
			src = inner
		}
		marker := harness.ForkMarker(src)
		name, err := n.Deps.Enroll(ctx, plan, sr, marker)
		if err != nil {
			return failed(plan, "joining the copy of session %s failed: %v", src, err)
		}
		if n.Deps.Spawned != nil {
			n.Deps.Spawned()
		}
		return api.SpawnResult{Agent: name, SessionID: marker, CLI: plan.CLI, Workdir: plan.Workdir, Access: string(plan.Access), Effort: strings.TrimSpace(sr.Effort)}
	}
	// Enroll before invoking any model. Every spawnable harness already has
	// a new-session path (the former warm-up used that same path).
	marker := harness.NewSessionMarker()
	plan.InitialContext = n.firstPrompt(req.From, plan, sr)
	name, err := n.Deps.Enroll(ctx, plan, sr, marker)
	if err != nil {
		return failed(plan, "joining the new session failed: %v", err)
	}
	if n.Deps.Spawned != nil {
		n.Deps.Spawned()
	}
	return api.SpawnResult{Agent: name, SessionID: marker, CLI: plan.CLI, Workdir: plan.Workdir, Access: string(plan.Access), Effort: strings.TrimSpace(sr.Effort)}
}

// concurrency answers a ConcurrencyCLI request: the limit and slots, after
// setting the limit to max when it is not 0. Only through the hub (its
// administrator sender), which lets only the machine's owner change it.
// ownerCheck runs Deps.OwnerCheck; without one, owner-only changes asked
// through the hub are refused.
func (n *Node) ownerCheck(ctx context.Context) error {
	if n.Deps.OwnerCheck == nil {
		return errors.New("this runner cannot check this computer's owner, so it does not take owner-only changes from the hub")
	}
	return n.Deps.OwnerCheck(ctx)
}

func (n *Node) concurrency(ctx context.Context, req harness.Request, max int) api.SpawnResult {
	if req.From != AdminSender {
		return denied("only this computer's owner can see or change how many agent CLIs run at once on machine %s", n.Machine)
	}
	if n.Deps.Concurrency == nil || n.Deps.SetConcurrency == nil {
		return denied("machine %s runs no shared runner (myco runner start --all), so it has no limit to change", n.Machine)
	}
	v := n.Deps.Concurrency()
	if max != 0 {
		if err := n.ownerCheck(ctx); err != nil {
			return denied("%s", err.Error())
		}
		var err error
		if v, err = n.Deps.SetConcurrency(max); err != nil {
			return api.SpawnResult{CLI: api.ConcurrencyCLI, Error: "changing the limit failed: " + err.Error()}
		}
	}
	// Also as text in Reply: hubs older than it keep only the fields they know.
	b, _ := json.Marshal(v)
	return api.SpawnResult{CLI: api.ConcurrencyCLI, Concurrency: v, Reply: string(b)}
}

func (n *Node) senderAllowed(from string) bool {
	senders := n.Senders
	if n.CurrentSenders != nil {
		if cur, err := n.CurrentSenders(); err == nil {
			senders = cur
		}
	}
	// The hub sends as "@admin" when an administrator starts a session from
	// the console. Agent names cannot contain "@", and the hub is what
	// vouches for every sender anyway; the directory and access rules
	// below still apply.
	if from == AdminSender {
		return true
	}
	return len(senders) == 0 || slices.Contains(senders, from) || slices.Contains(senders, "*")
}

// AdminSender is the hub's sender for administrators (app.AdminSender).
const AdminSender = "@admin"

// Check validates a request against the policy and resolves it.
func (n *Node) Check(sr api.SpawnRequest) (Plan, error) {
	cli := strings.TrimSpace(sr.CLI)
	if cli == "" {
		cli = "claude"
	}
	if cli == ExecCLI {
		return n.checkShell(sr)
	}
	if !slices.Contains(SpawnableCLIs, cli) {
		return Plan{}, fmt.Errorf("cannot spawn %q: supported CLIs are %s", cli, strings.Join(SpawnableCLIs, ", "))
	}
	access, err := n.access(sr.Access)
	if err != nil {
		return Plan{}, err
	}
	dir, err := n.dir(sr.Dir)
	if err != nil {
		return Plan{}, err
	}
	return Plan{CLI: cli, Name: n.name(sr.Name, cli, dir), Workdir: dir, Access: access}, nil
}

var accessRank = map[harness.Access]int{harness.AccessReadonly: 1, harness.AccessWorkspace: 2, harness.AccessFull: 3}

func (n *Node) access(requested string) (harness.Access, error) {
	limit := n.Policy.MaxAccess
	if limit == "" {
		limit = harness.AccessWorkspace
	}
	if requested == "" {
		requested = string(harness.AccessWorkspace)
	}
	a, err := harness.ParseAccess(requested)
	if err != nil || a == "" {
		return "", fmt.Errorf("access must be readonly, workspace or full")
	}
	if accessRank[a] > accessRank[limit] {
		return "", fmt.Errorf("access %s is above this machine's limit (%s); the machine's owner can raise it with spawn.max_access in ~/.myco/machine.yaml", a, limit)
	}
	return a, nil
}

// AutoDirRoot is where new conversations get a folder when none is given:
// ~/myco/<name>. Only a missing folder directly inside it is made.
const AutoDirRoot = "myco"

// autoDir: p is a new folder directly inside ~/myco, or directly inside
// one of the allowed folders (no "..", not the folder itself, no dot
// name): the places a missing working directory is made.
func (n *Node) autoDir(p string) bool {
	if n.Policy.Home == "" {
		return false
	}
	clean := filepath.Clean(p)
	base := filepath.Base(clean)
	if base == "." || strings.HasPrefix(base, ".") {
		return false
	}
	parent := filepath.Dir(clean)
	if parent == filepath.Join(n.Policy.Home, AutoDirRoot) {
		return true
	}
	for _, r := range n.Policy.Dirs {
		if root := filepath.Clean(n.expand(r)); filepath.IsAbs(root) && parent == root {
			return true
		}
	}
	return false
}

// allowedPath says whether a folder not made yet would be inside an
// allowed root (by its path, as written or with the root's links resolved).
func (n *Node) allowedPath(p string) bool {
	roots := n.Policy.Dirs
	if len(roots) == 0 {
		roots = []string{n.Policy.Home}
	}
	for _, r := range roots {
		root := filepath.Clean(n.expand(r))
		if osutil.Within(p, root) {
			return true
		}
		if real, err := filepath.EvalSymlinks(root); err == nil && osutil.Within(p, real) {
			return true
		}
	}
	return false
}

// info answers an info request: the policy as the owner wrote it, and what
// is on this machine.
func (n *Node) info(ctx context.Context) *api.MachineInfo {
	if n.LoadPolicy != nil {
		if p, err := n.LoadPolicy(); err == nil {
			n.Policy = p
		}
	}
	dirs := slices.Clone(n.Policy.Dirs)
	if len(dirs) == 0 {
		dirs = []string{"~"}
	}
	limit := n.Policy.MaxAccess
	if limit == "" {
		limit = harness.AccessWorkspace
	}
	info := &api.MachineInfo{Dirs: dirs, NewDir: n.newDir(), MaxAccess: string(limit), Home: n.Policy.Home,
		AIs: []api.MachineAI{}, Sessions: []api.MachineSession{}}
	if n.Deps.Concurrency != nil {
		info.Concurrency = n.Deps.Concurrency()
	}
	info.System = systemInfo()
	if n.Deps.Machine != nil {
		ais, sessions := n.Deps.Machine(ctx)
		if ais != nil {
			info.AIs = ais
		}
		if sessions != nil {
			info.Sessions = sessions
		}
	}
	return info
}

// NoInstallTarget is the answer to an install request that names no AI:
// a hub older than installs drops the name.
const NoInstallTarget = "name the AI to install"

// installAI answers AIInstallCLI (start installing target) and
// AIInstallStatusCLI (how the last one went): its owner's call only.
func (n *Node) installAI(ctx context.Context, req harness.Request, cli, target string) api.SpawnResult {
	if req.From != AdminSender {
		return denied("only the computer's owner may install AIs on it")
	}
	if err := n.ownerCheck(ctx); err != nil {
		return denied("%s", err.Error())
	}
	if n.Deps.InstallAI == nil {
		return denied("this runner cannot install AIs; install it on the computer")
	}
	if target == "" {
		return api.SpawnResult{CLI: cli, Error: NoInstallTarget}
	}
	st, err := n.Deps.InstallAI(ctx, target, cli == api.AIInstallCLI)
	if err != nil {
		return api.SpawnResult{CLI: cli, Error: err.Error()}
	}
	return api.SpawnResult{CLI: cli, AIInstall: st}
}

// newDir is where a conversation started without a folder gets one:
// ~/myco when it is allowed, else the first allowed folder.
func (n *Node) newDir() string {
	auto := "~/" + AutoDirRoot
	if len(n.Policy.Dirs) == 0 || n.Policy.Home == "" {
		return auto
	}
	p := filepath.Join(n.Policy.Home, AutoDirRoot)
	for _, r := range n.Policy.Dirs {
		if root := filepath.Clean(n.expand(r)); filepath.IsAbs(root) && osutil.Within(p, root) {
			return auto
		}
	}
	return n.Policy.Dirs[0]
}

func (n *Node) expand(p string) string {
	return osutil.ExpandHome(strings.TrimSpace(p), n.Policy.Home)
}

// dir resolves the working directory: absolute, symlinks resolved, existing,
// inside an allowed root and outside credentials directories.
func (n *Node) dir(requested string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		return "", errors.New("pass the directory to start the session in (--dir)")
	}
	p := n.expand(requested)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("directory %q must be absolute or start with ~/", requested)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil && n.autoDir(p) && !n.allowedPath(p) &&
		filepath.Dir(filepath.Clean(p)) == filepath.Join(n.Policy.Home, AutoDirRoot) {
		// A conversation started without a folder gets ~/myco/<name>; where
		// ~/myco is not allowed, the same name goes in the first allowed
		// folder instead (an App that did not know which folders are allowed).
		if root := filepath.Clean(n.expand(n.newDir())); filepath.IsAbs(root) {
			p = filepath.Join(root, filepath.Base(p))
			real, err = filepath.EvalSymlinks(p)
		}
	}
	if err != nil && n.autoDir(p) && n.allowedPath(p) {
		// A new conversation the app named a folder for under ~/myco
		//: make it, nothing else.
		if mkErr := os.MkdirAll(p, 0o755); mkErr == nil {
			real, err = filepath.EvalSymlinks(p)
		}
	}
	if err != nil {
		return "", fmt.Errorf("directory %s does not exist on machine %s", requested, n.Machine)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", requested)
	}
	roots := n.Policy.Dirs
	if len(roots) == 0 {
		roots = []string{n.Policy.Home}
	}
	inside := false
	for _, r := range roots {
		root, err := filepath.EvalSymlinks(n.expand(r))
		if err != nil {
			continue
		}
		if osutil.Within(real, root) {
			inside = true
			break
		}
	}
	if !inside {
		return "", fmt.Errorf("directory %s is outside the folders this computer allows (%s); its owner can change spawn.dirs in ~/.myco/machine.yaml there",
			requested, strings.Join(roots, ", "))
	}
	// By path component of the resolved directory, not by prefix of Home:
	// Home may itself be a symlink (or an 8.3 short name on Windows), and
	// then no resolved path would ever start with it.
	if osutil.InCredentialDir(real) {
		return "", fmt.Errorf("refusing to start a session inside a credentials directory (%s)", strings.Join(credentialDirs, ", "))
	}
	return real, nil
}

// name returns the agent name: the requested one with the machine prefix
// added when missing, or <prefix><dir>-<cli>.
func (n *Node) name(requested, cli, dir string) string {
	return nameUnder(n.Prefix, requested, cli, dir)
}

// shellPrefix is the prefix the hub gave a shell node's token: the one in
// this node's own name there, else machine.yaml's.
func (n *Node) shellPrefix() string {
	if p, ok := strings.CutSuffix(n.NodeName, "machine"); ok && p != "" {
		return p
	}
	return n.Prefix
}

func nameUnder(prefix, requested, cli, dir string) string {
	requested = strings.ToLower(strings.TrimSpace(requested))
	if requested != "" {
		if strings.HasPrefix(requested, prefix) {
			return requested
		}
		return prefix + requested
	}
	return prefix + slug(filepath.Base(dir)) + "-" + cli
}

func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "agent"
	}
	return out
}

func (n *Node) firstPrompt(from string, p Plan, sr api.SpawnRequest) string {
	var b strings.Builder
	if sr.ForkFrom != "" {
		fmt.Fprintf(&b, "[myco] This session is a copy of session %s, made by %q through myco on machine %s, in %s. You keep everything from the original conversation; the original continues separately.\n", sr.ForkFrom, from, n.Machine, p.Workdir)
	} else {
		fmt.Fprintf(&b, "[myco] This session was started by agent %q through myco on machine %s, in %s.\n", from, n.Machine, p.Workdir)
	}
	fmt.Fprintf(&b, "You join the myco network as agent %q; this is your first task, and later tasks resume this session.\n", p.Name)
	if d := strings.TrimSpace(sr.Description); d != "" {
		fmt.Fprintf(&b, "Its role: %s\n", d)
	}
	if pr := strings.TrimSpace(sr.Prompt); pr != "" {
		fmt.Fprintf(&b, "\nFirst instructions from %s:\n%s\n", from, pr)
	}
	b.WriteString("\nCarry out the task below, together with any first instructions above.\n")
	return b.String()
}

// takeOver starts (or, switching back, resumes) a session whose first prompt
// is the handover note, then binds it to the node it takes over.
func (n *Node) takeOver(ctx context.Context, h harness.Harness, plan Plan, sr api.SpawnRequest, env []string, prov *harness.ProviderSettings) api.SpawnResult {
	if n.Deps.TakeOver == nil {
		return denied("this machine's myco cannot take nodes over; upgrade it (myco upgrade)")
	}
	if sr.ForkFrom != "" {
		return denied("a take-over cannot also copy a session")
	}
	timeout := n.FirstTurnTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var b strings.Builder
	b.WriteString(strings.TrimSpace(sr.Brief))
	fmt.Fprintf(&b, "\n\n[myco] This session runs on machine %s, in %s. Do not start any work in this turn: your tasks arrive as messages next. Reply with one short line confirming you have read the handover note.\n", n.Machine, plan.Workdir)
	first := harness.Request{Prompt: b.String(), Workdir: plan.Workdir, Env: env, Provider: prov, SessionID: sr.ResumeSession}
	out, err := h.Run(turnCtx, first)
	if err != nil {
		if sr.ResumeSession != "" {
			return failed(plan, "resuming session %s failed: %v", sr.ResumeSession, err)
		}
		return failed(plan, "starting the %s session failed: %v", plan.CLI, err)
	}
	session := out.SessionID
	if session == "" {
		session = sr.ResumeSession
	}
	if session == "" {
		return failed(plan, "%s did not report a session id, so the session could not take the node over", plan.CLI)
	}
	name, err := n.Deps.TakeOver(ctx, plan, sr, session)
	if err != nil {
		return failed(plan, "the session started (%s) but taking the node over failed: %v", session, err)
	}
	if n.Deps.Spawned != nil {
		n.Deps.Spawned()
	}
	return api.SpawnResult{Agent: name, SessionID: session, CLI: plan.CLI, Workdir: plan.Workdir,
		Access: string(plan.Access), Reply: strings.TrimSpace(out.Output)}
}

func denied(format string, args ...any) api.SpawnResult {
	return api.SpawnResult{Denied: true, Error: fmt.Sprintf(format, args...)}
}

func failed(p Plan, format string, args ...any) api.SpawnResult {
	return api.SpawnResult{CLI: p.CLI, Workdir: p.Workdir, Access: string(p.Access), Error: fmt.Sprintf(format, args...)}
}

// checkShell validates a shell node: whoever it allows runs commands with
// the runner user's full rights, so the machine must allow full access, and
// only the hub admin can ask (the hub then supplies an exec enrollment).
func (n *Node) checkShell(sr api.SpawnRequest) (Plan, error) {
	if sr.EnrollToken == "" {
		return Plan{}, errors.New("shell nodes can only be added by the hub's administrator (in the myco app)")
	}
	if n.Policy.MaxAccess != harness.AccessFull {
		limit := n.Policy.MaxAccess
		if limit == "" {
			limit = harness.AccessWorkspace
		}
		return Plan{}, fmt.Errorf("a shell node runs commands with full rights, but machine %s allows at most %s; the machine's owner can allow it with spawn.max_access: full in ~/.myco/machine.yaml",
			n.Machine, limit)
	}
	dir, err := n.dir(sr.Dir)
	if err != nil {
		return Plan{}, err
	}
	return Plan{CLI: ExecCLI, Name: nameUnder(n.shellPrefix(), sr.Name, "shell", dir), Workdir: dir, Access: harness.AccessFull}, nil
}

// join adds this machine to another workspace of the same server with its
// join link. A link to any other server is refused: whoever can send to
// this node could otherwise hand the machine to a hub of their choosing.
func (n *Node) join(ctx context.Context, link string) api.SpawnResult {
	if n.Deps.JoinHub == nil {
		return denied("this machine's myco cannot join other workspaces from here; run there: myco machine join --link <link>")
	}
	hub, tok, err := SplitJoinLink(link)
	if err != nil {
		return denied("%v", err)
	}
	if !SameServer(hub, n.Hub) {
		return denied("join link %s is not on this hub's server (%s); join other servers on the machine itself: myco machine join --link <link>", hub, n.Hub)
	}
	node, err := n.Deps.JoinHub(ctx, hub, tok)
	if err != nil {
		return api.SpawnResult{Error: fmt.Sprintf("joining %s failed: %v", hub, err)}
	}
	return api.SpawnResult{Joined: hub, MachineNode: node}
}

// SplitJoinLink takes a join link (<hub>/j/<token>[/<project>]) apart.
func SplitJoinLink(link string) (hub, token string, err error) {
	l := strings.TrimSpace(link)
	i := strings.LastIndex(l, "/j/")
	if i < 0 || !strings.HasPrefix(l, "http") {
		return "", "", fmt.Errorf("not a join link: %q", l)
	}
	hub, token = strings.TrimRight(l[:i], "/"), strings.Trim(l[i+3:], "/ ")
	token, _, _ = strings.Cut(token, "/")
	if token == "" {
		return "", "", fmt.Errorf("not a join link: %q", l)
	}
	return hub, token, nil
}

// SameServer reports whether hub URLs a and b are on one server (scheme,
// host and port; the workspace path may differ).
func SameServer(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil || ua.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// providerFor is the provider a session of cli starts with: the machine
// node's own setting for that CLI, else what the runner passed.
func (n *Node) providerFor(cli string, fallback *harness.ProviderSettings) *harness.ProviderSettings {
	if n.Deps.ProviderFor != nil {
		if p := n.Deps.ProviderFor(cli); p != nil {
			return p
		}
	}
	return fallback
}
