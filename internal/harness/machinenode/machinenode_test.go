package machinenode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type fakeCLI struct {
	got  harness.Request
	opts harness.Options
	out  harness.Result
	err  error
}

func (f *fakeCLI) Name() string { return "fake" }
func (f *fakeCLI) Run(_ context.Context, r harness.Request) (harness.Result, error) {
	f.got = r
	return f.out, f.err
}

type rig struct {
	home     string
	node     *Node
	cli      *fakeCLI
	enrolled []Plan
	spawned  int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	home := t.TempDir()
	for _, d := range []string{"code/app", ".ssh/keys", ".myco"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r := &rig{home: home, cli: &fakeCLI{out: harness.Result{Output: " ready ", SessionID: "sess-1"}}}
	r.node = &Node{Machine: "wsl", Prefix: "wsl-", Policy: Policy{Home: home}, Senders: []string{"lead"},
		Deps: Deps{
			NewHarness: func(cli string, opts harness.Options) (harness.Harness, error) {
				r.cli.opts = opts
				return r.cli, nil
			},
			Installed: func(string) bool { return true },
			Enroll: func(_ context.Context, p Plan, _ api.SpawnRequest, sid string) (string, error) {
				if _, copy := harness.ForkSource(sid); sid != "sess-1" && !copy && !harness.IsNewSession(sid) {
					t.Errorf("enrolled session %q", sid)
				}
				r.enrolled = append(r.enrolled, p)
				return p.Name, nil
			},
			Spawned: func() { r.spawned++ },
		}}
	return r
}

func (r *rig) run(t *testing.T, from string, req api.SpawnRequest) api.SpawnResult {
	t.Helper()
	b, _ := json.Marshal(req)
	out, err := r.node.Run(context.Background(), harness.Request{From: from, Body: string(b), Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	var res api.SpawnResult
	if err := json.Unmarshal([]byte(out.Output), &res); err != nil {
		t.Fatalf("result is not a SpawnResult: %q", out.Output)
	}
	return res
}

func TestSpawnHappyPath(t *testing.T) {
	r := newRig(t)
	res := r.run(t, "lead", api.SpawnRequest{CLI: "claude", Dir: "~/code/app", Name: "reviewer", Description: "reviews the app", Prompt: "read README"})
	if res.Denied || res.Error != "" {
		t.Fatalf("spawn failed: %+v", res)
	}
	// The resolved path (on Windows the temp dir is an 8.3 short name).
	want, _ := filepath.EvalSymlinks(filepath.Join(r.home, "code", "app"))
	if res.Agent != "wsl-reviewer" || !harness.IsNewSession(res.SessionID) || res.Workdir != want || res.Access != "workspace" || res.Reply != "" {
		t.Fatalf("result: %+v", res)
	}
	if r.cli.got.Prompt != "" || r.cli.opts.Access != harness.AccessWorkspace {
		t.Fatalf("first turn ran with %+v / %+v", r.cli.got, r.cli.opts)
	}
	for _, s := range []string{`"lead"`, "wsl-reviewer", "reviews the app", "read README", "Carry out the task below"} {
		if !strings.Contains(r.enrolled[0].InitialContext, s) {
			t.Errorf("first prompt lacks %q:\n%s", s, r.cli.got.Prompt)
		}
	}
	if len(r.enrolled) != 1 || r.spawned != 1 {
		t.Fatalf("enrolled %d, spawned signal %d", len(r.enrolled), r.spawned)
	}
}

func TestDefaultNameAndCLI(t *testing.T) {
	r := newRig(t)
	res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"})
	if res.Agent != "wsl-app-claude" || res.CLI != "claude" {
		t.Fatalf("defaults: %+v", res)
	}
	if got := r.node.name("wsl-already-prefixed", "codex", "/x"); got != "wsl-already-prefixed" {
		t.Errorf("prefix added twice: %s", got)
	}
	if got := slug("Mon Projet_été!"); got != "mon-projet-t" {
		t.Errorf("slug: %q", got)
	}
}

func TestSendersFromAllowFrom(t *testing.T) {
	r := newRig(t)
	if res := r.run(t, "stranger", api.SpawnRequest{Dir: "~/code/app"}); !res.Denied || !strings.Contains(res.Error, "allow_from") {
		t.Fatalf("stranger: %+v", res)
	}
	// The hub let it through for a project with a terminal here (it checked
	// the folder): the node starts it; the folder rules still apply.
	b, _ := json.Marshal(api.SpawnRequest{Dir: "~/code/app", CLI: "claude"})
	out, err := r.node.Run(context.Background(), harness.Request{From: "stranger", Body: string(b), Type: "task", GrantedBy: "project:cc"})
	if err != nil || strings.Contains(out.Output, "allow_from") {
		t.Fatalf("granted by a project: %v %s", err, out.Output)
	}
	// The live allow_from wins over the start-up copy (admin changed it).
	r.node.CurrentSenders = func() ([]string, error) { return []string{"stranger"}, nil }
	if res := r.run(t, "stranger", api.SpawnRequest{Dir: "~/code/app"}); res.Denied {
		t.Fatalf("stranger after allow_from change: %+v", res)
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); !res.Denied {
		t.Fatal("lead was removed from allow_from but still allowed")
	}
	// Inherited from a link without allow_from: any agent (rule agreed for spawn).
	r.node.CurrentSenders = func() ([]string, error) { return []string{}, nil }
	if res := r.run(t, "anyone", api.SpawnRequest{Dir: "~/code/app"}); res.Denied {
		t.Fatalf("empty allow_from should admit any agent: %+v", res)
	}
	if len(r.enrolled) != 3 { // the project's, stranger's and anyone's
		t.Fatalf("enrolled %d", len(r.enrolled))
	}
}

func TestDirectoryPolicy(t *testing.T) {
	r := newRig(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(r.home, "code", "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.home, ".ssh"), filepath.Join(r.home, "code", "keys")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ dir, want string }{
		{"", "pass the directory"},
		{"code/app", "absolute"},
		{"~/missing", "does not exist"},
		{outside, "outside the folders"},
		{"~/code/escape", "outside the folders"}, // symlink out of home
		{"~/.ssh/keys", "credentials directory"}, // inside home but a credentials dir
		{"~/code/keys", "credentials directory"}, // symlink into one
		{"~/.myco", "credentials directory"},
	} {
		res := r.run(t, "lead", api.SpawnRequest{Dir: tc.dir})
		if !res.Denied || !strings.Contains(res.Error, tc.want) {
			t.Errorf("dir %q: %+v, want denied with %q", tc.dir, res, tc.want)
		}
	}
	// Narrowed roots in machine.yaml.
	r.node.Policy.Dirs = []string{"~/code/app"}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); res.Denied {
		t.Fatalf("allowed root: %+v", res)
	}
	if err := os.MkdirAll(filepath.Join(r.home, "other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/other"}); !res.Denied {
		t.Fatal("dir outside the narrowed roots was allowed")
	}
	if len(r.enrolled) != 1 {
		t.Fatalf("only the allowed request may enroll, got %d", len(r.enrolled))
	}
}

// A missing folder directly inside ~/myco is made (a new conversation the
// app named one for); anywhere else a missing folder is still refused.
func TestAutoDir(t *testing.T) {
	r := newRig(t)
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/myco/写周报"}); res.Denied {
		t.Fatalf("~/myco/<name>: %+v", res)
	}
	if st, err := os.Stat(filepath.Join(r.home, "myco", "写周报")); err != nil || !st.IsDir() {
		t.Fatalf("folder not made: %v", err)
	}
	for _, dir := range []string{"~/myco/a/b", "~/myco/../escape", "~/myco/.hidden", "~/elsewhere"} {
		if res := r.run(t, "lead", api.SpawnRequest{Dir: dir}); !res.Denied || !strings.Contains(res.Error, "does not exist") {
			t.Errorf("%s: %+v, want refused as missing", dir, res)
		}
	}
	if _, err := os.Stat(filepath.Join(r.home, "escape")); err == nil {
		t.Fatal("made a folder outside ~/myco")
	}
}

// A machine that limits folders: a new conversation's folder goes inside
// the first one (~/myco is not allowed there), and nothing is made outside.
func TestAutoDirInsideAllowedFolders(t *testing.T) {
	r := newRig(t)
	r.node.Policy.Dirs = []string{"~/code"}
	res := r.run(t, "lead", api.SpawnRequest{CLI: api.InfoCLI})
	if res.Denied || res.Info == nil || res.Info.NewDir != "~/code" || len(res.Info.Dirs) != 1 || res.Info.Dirs[0] != "~/code" || res.Info.MaxAccess != "workspace" {
		t.Fatalf("info: %+v %+v", res, res.Info)
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/reviewer"}); res.Denied {
		t.Fatalf("~/code/<name>: %+v", res)
	}
	if st, err := os.Stat(filepath.Join(r.home, "code", "reviewer")); err != nil || !st.IsDir() {
		t.Fatalf("folder not made: %v", err)
	}
	// An App that did not know asks for ~/myco/<name>: it goes in the
	// first allowed folder instead, and nothing is made in ~/myco.
	want, _ := filepath.EvalSymlinks(filepath.Join(r.home, "code")) // as the machine resolves it (8.3 names on Windows)
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/myco/x"}); res.Denied || res.Workdir != filepath.Join(want, "x") {
		t.Fatalf("~/myco/<name> where ~/myco is not allowed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(r.home, "myco", "x")); err == nil {
		t.Fatal("made a folder outside the allowed ones")
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/elsewhere/x"}); !res.Denied {
		t.Fatalf("any other folder outside stays refused: %+v", res)
	}
	r.node.Policy.Dirs = nil
	if res := r.run(t, "lead", api.SpawnRequest{CLI: api.InfoCLI}); res.Info == nil || res.Info.NewDir != "~/myco" || res.Info.Dirs[0] != "~" {
		t.Fatalf("unlimited: %+v", res.Info)
	}
}

func TestAccessCap(t *testing.T) {
	r := newRig(t)
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app", Access: "full"}); !res.Denied || !strings.Contains(res.Error, "above this machine's limit (workspace)") {
		t.Fatalf("full under the default cap: %+v", res)
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app", Access: "readonly"}); res.Denied || res.Access != "readonly" {
		t.Fatalf("readonly: %+v", res)
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app", Access: "root"}); !res.Denied {
		t.Fatal("bogus access accepted")
	}
	r.node.Policy.MaxAccess = harness.AccessFull // set locally in machine.yaml
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app", Access: "full"}); res.Denied || res.Access != "full" {
		t.Fatalf("full with max_access full: %+v", res)
	}
	r.node.Policy.MaxAccess = harness.AccessReadonly
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); !res.Denied {
		t.Fatal("default workspace allowed under a readonly cap")
	}
}

func TestRefusalsAndFailuresAreResults(t *testing.T) {
	r := newRig(t)
	if res := r.run(t, "lead", api.SpawnRequest{CLI: "bash", Dir: "~/code/app"}); !res.Denied || !strings.Contains(res.Error, "supported CLIs") {
		t.Errorf("unsupported cli: %+v", res)
	}
	out, _ := r.node.Run(context.Background(), harness.Request{From: "lead", Body: "rm -rf /"})
	if !strings.Contains(out.Output, `"denied":true`) {
		t.Errorf("non-JSON body: %s", out.Output)
	}
	r.node.Deps.Installed = func(string) bool { return false }
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); !res.Denied || !strings.Contains(res.Error, "not installed") {
		t.Errorf("missing cli: %+v", res)
	}
	r.node.Deps.Installed = func(string) bool { return true }
	r.node.Deps.Enroll = func(context.Context, Plan, api.SpawnRequest, string) (string, error) {
		return "", errors.New("conflict: agent wsl-app-claude already exists")
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); !strings.Contains(res.Error, "already exists") {
		t.Errorf("enroll failure: %+v", res)
	}
	if r.spawned != 0 {
		t.Fatalf("spawned signal on failure: %d", r.spawned)
	}
}

// Home itself may be a symlink (or a Windows short name): resolved working
// directories never start with it, so credential directories must still be
// refused by what they are, not by prefix.
func TestCredentialDirsWhenHomeIsASymlink(t *testing.T) {
	r := newRig(t)
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(r.home, link); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	r.node.Policy.Home = link
	for _, dir := range []string{"~/.ssh/keys", "~/.myco"} {
		if res := r.run(t, "lead", api.SpawnRequest{Dir: dir}); !res.Denied || !strings.Contains(res.Error, "credentials directory") {
			t.Errorf("dir %q with a symlinked home: %+v, want denied", dir, res)
		}
	}
	if res := r.run(t, "lead", api.SpawnRequest{Dir: "~/code/app"}); res.Denied {
		t.Errorf("an ordinary directory under a symlinked home: %+v", res)
	}
}

// A shell node runs no first turn, needs the hub's exec token (admin only)
// and a machine that allows full access.
func TestSpawnShellNode(t *testing.T) {
	r := newRig(t)
	r.node.Deps.Enroll = func(_ context.Context, p Plan, sr api.SpawnRequest, sid string) (string, error) {
		if sid != "" || sr.EnrollToken != "tok" {
			t.Errorf("shell node enrolled with session %q, token %q", sid, sr.EnrollToken)
		}
		r.enrolled = append(r.enrolled, p)
		return p.Name, nil
	}
	if res := r.run(t, "lead", api.SpawnRequest{CLI: "exec", Dir: "~/code/app"}); !res.Denied || !strings.Contains(res.Error, "administrator") {
		t.Fatalf("without the hub's token: %+v", res)
	}
	req := api.SpawnRequest{CLI: "exec", Dir: "~/code/app", EnrollToken: "tok"}
	if res := r.run(t, "lead", req); !res.Denied || !strings.Contains(res.Error, "spawn.max_access: full") {
		t.Fatalf("workspace machine must refuse: %+v", res)
	}
	r.node.Policy.MaxAccess = harness.AccessFull
	res := r.run(t, "lead", req)
	if res.Denied || res.Error != "" || res.Agent != "wsl-app-shell" || res.Access != "full" {
		t.Fatalf("spawn: %+v", res)
	}
	if r.cli.got.Prompt != "" || len(r.enrolled) != 1 || r.enrolled[0].CLI != "exec" || r.spawned != 1 {
		t.Fatalf("ran a first turn or did not enroll: %+v %+v", r.cli.got, r.enrolled)
	}
	// The hub's token admits names under this node's own name there, which
	// is not always machine.yaml's prefix.
	r.node.NodeName = "wsl-2-machine"
	if res := r.run(t, "lead", req); res.Error != "" || res.Agent != "wsl-2-app-shell" {
		t.Fatalf("spawn on a renumbered computer: %+v", res)
	}
}

// The local policy is read again before every request: allowing shell
// nodes in machine.yaml (from the app) applies without restarting the
// runner, and so does taking it back.
func TestPolicyReloadedPerRequest(t *testing.T) {
	r := newRig(t)
	r.node.Deps.Enroll = func(_ context.Context, p Plan, _ api.SpawnRequest, _ string) (string, error) { return p.Name, nil }
	limit := harness.AccessWorkspace
	r.node.LoadPolicy = func() (Policy, error) {
		p := r.node.Policy
		p.MaxAccess = limit
		return p, nil
	}
	req := api.SpawnRequest{CLI: "exec", Dir: "~/code/app", EnrollToken: "tok"}
	if res := r.run(t, "lead", req); !res.Denied {
		t.Fatalf("not allowed yet: %+v", res)
	}
	limit = harness.AccessFull
	if res := r.run(t, "lead", req); res.Denied || res.Error != "" {
		t.Fatalf("allowed in machine.yaml since: %+v", res)
	}
	limit = harness.AccessWorkspace
	if res := r.run(t, "lead", req); !res.Denied {
		t.Fatalf("taken back: %+v", res)
	}
}

type forkCLI struct{ *fakeCLI }

func (forkCLI) CanFork() {}

// Copying a session joins the copy at once, with no turn: its first task
// makes the copy. CLIs that cannot fork are refused.
func TestSpawnForksASession(t *testing.T) {
	r := newRig(t)
	req := api.SpawnRequest{CLI: "claude", Dir: "~/code/app", Name: "reviewer-2", ForkFrom: "sess-orig"}
	if res := r.run(t, "lead", req); !res.Denied || !strings.Contains(res.Error, "cannot copy") {
		t.Fatalf("non-forking CLI: %+v", res)
	}
	r.node.Deps.NewHarness = func(cli string, opts harness.Options) (harness.Harness, error) { return forkCLI{r.cli}, nil }
	res := r.run(t, "lead", req)
	src, ok := harness.ForkSource(res.SessionID)
	if res.Denied || res.Error != "" || !ok || src != "sess-orig" {
		t.Fatalf("fork: %+v", res)
	}
	if r.cli.got.Prompt != "" {
		t.Fatalf("no turn should run when copying: %+v", r.cli.got)
	}
	// Copying a copy that has not run yet copies its source.
	req.ForkFrom, req.Name = res.SessionID, "reviewer-3"
	res2 := r.run(t, "lead", req)
	if src, _ := harness.ForkSource(res2.SessionID); src != "sess-orig" || res2.SessionID == res.SessionID {
		t.Fatalf("copy of a copy: %+v", res2)
	}
}

func TestJoinAnotherWorkspaceOfTheSameServer(t *testing.T) {
	r := newRig(t)
	r.node.Hub = "https://hub.example.com"
	var joined []string
	r.node.Deps.JoinHub = func(_ context.Context, hub, tok string) (string, error) {
		joined = append(joined, hub+" "+tok)
		return "wsl-machine", nil
	}
	res := r.run(t, "lead", api.SpawnRequest{JoinLink: "https://hub.example.com/w/team-b/j/myco_enroll_x/proj"})
	if res.Denied || res.Error != "" || res.Joined != "https://hub.example.com/w/team-b" || res.MachineNode != "wsl-machine" {
		t.Fatalf("join: %+v", res)
	}
	if len(joined) != 1 || joined[0] != "https://hub.example.com/w/team-b myco_enroll_x" {
		t.Fatalf("joined %v", joined)
	}
	// Another server, or someone not allowed to start sessions here: no.
	for _, link := range []string{"https://evil.example.com/j/t", "http://hub.example.com/j/t", "https://hub.example.com:8443/j/t", "not a link"} {
		if res := r.run(t, "lead", api.SpawnRequest{JoinLink: link}); !res.Denied {
			t.Errorf("%s: should be refused, got %+v", link, res)
		}
	}
	if res := r.run(t, "stranger", api.SpawnRequest{JoinLink: "https://hub.example.com/w/team-b/j/t"}); !res.Denied {
		t.Errorf("a sender outside allow_from joined the machine elsewhere: %+v", res)
	}
	if len(joined) != 1 {
		t.Fatalf("refused links must not join: %v", joined)
	}
	// An older myco on the machine: the request says so.
	r.node.Deps.JoinHub = nil
	if res := r.run(t, "lead", api.SpawnRequest{JoinLink: "https://hub.example.com/w/team-b/j/t"}); !res.Denied {
		t.Errorf("without JoinHub: %+v", res)
	}
}

// A take-over (a handover): the first prompt is the handover note, the
// session takes the existing node over instead of enrolling a new one;
// switching back resumes the old session.
func TestSpawnTakesANodeOver(t *testing.T) {
	r := newRig(t)
	req := api.SpawnRequest{CLI: "codex", Dir: "~/code/app", Name: "docs", TakeOver: "myco_takeover_x", Brief: "[myco] Handover: you now are the agent docs."}
	if res := r.run(t, "lead", req); !res.Denied || !strings.Contains(res.Error, "cannot take nodes over") {
		t.Fatalf("an older machine (no TakeOver): %+v", res)
	}
	var took []string
	r.node.Deps.TakeOver = func(_ context.Context, p Plan, sr api.SpawnRequest, sid string) (string, error) {
		took = append(took, sr.TakeOver+" "+sid)
		return "docs", nil
	}
	res := r.run(t, "lead", req)
	if res.Denied || res.Error != "" || res.Agent != "docs" || res.SessionID != "sess-1" || len(r.enrolled) != 0 || r.spawned != 1 {
		t.Fatalf("take-over: %+v (enrolled %d)", res, len(r.enrolled))
	}
	if !strings.HasPrefix(r.cli.got.Prompt, req.Brief) || !strings.Contains(r.cli.got.Prompt, "Do not start any work") || r.cli.got.SessionID != "" {
		t.Fatalf("first turn: %+v", r.cli.got)
	}
	// Switching back: the old session resumes.
	req.ResumeSession = "sess-old"
	r.cli.out.SessionID = ""
	res = r.run(t, "lead", req)
	if res.Error != "" || res.SessionID != "sess-old" || r.cli.got.SessionID != "sess-old" || took[len(took)-1] != "myco_takeover_x sess-old" {
		t.Fatalf("switch back: %+v / %+v / %v", res, r.cli.got, took)
	}
}

// Only the workspace's administrator may upgrade the machine's myco; the
// answer says from what to what, and whether the runner restarts.
func TestUpgradeRequest(t *testing.T) {
	r := newRig(t)
	var asked []string
	r.node.Deps.Upgrade = func(_ context.Context, v string) (api.MachineUpgrade, error) {
		asked = append(asked, v)
		return api.MachineUpgrade{From: "v0.20.19", To: "v0.20.29", Restarting: true}, nil
	}
	if res := r.run(t, "lead", api.SpawnRequest{CLI: api.UpgradeCLI}); !res.Denied || len(asked) != 0 {
		t.Fatalf("an agent upgraded the machine: %+v", res)
	}
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.UpgradeCLI, Version: "v0.20.29"})
	if res.Upgrade == nil || res.Upgrade.To != "v0.20.29" || !res.Upgrade.Restarting || len(asked) != 1 || asked[0] != "v0.20.29" {
		t.Fatalf("upgrade: %+v %v", res, asked)
	}
	r.node.Deps.Upgrade = func(context.Context, string) (api.MachineUpgrade, error) {
		return api.MachineUpgrade{}, errors.New("cannot replace /usr/local/bin/myco")
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.UpgradeCLI}); res.Error == "" || res.Upgrade != nil {
		t.Fatalf("failure: %+v", res)
	}
}

func TestProcessStopRequiresAdministratorAndDedicatedEffect(t *testing.T) {
	r := newRig(t)
	calls := 0
	r.node.Deps.StopProcess = func(_ context.Context, ref string) (*api.MachineProcess, error) {
		calls++
		if ref != "verified" {
			return nil, errors.New("identity changed")
		}
		return &api.MachineProcess{PID: 50, Name: "worker", Created: "creation"}, nil
	}
	if got := r.run(t, "lead", api.SpawnRequest{CLI: api.StopProcessCLI, ProcessRef: "verified"}); !got.Denied || calls != 0 {
		t.Fatalf("agent could stop processes: %+v", got)
	}
	got := r.run(t, AdminSender, api.SpawnRequest{CLI: api.StopProcessCLI, ProcessRef: "verified"})
	if got.StoppedProcess == nil || calls != 1 || len(r.enrolled) != 0 {
		t.Fatalf("not a dedicated action: %+v", got)
	}
	got = r.run(t, AdminSender, api.SpawnRequest{CLI: api.StopProcessCLI, ProcessRef: "stale"})
	if !got.Denied || calls != 2 {
		t.Fatalf("identity rejection lost: %+v", got)
	}
}

// How many agent CLIs run at once: only through the hub (which lets only
// the machine's owner change it), and in the info the console shows.
func TestConcurrencyRequest(t *testing.T) {
	r := newRig(t)
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI}); !res.Denied || !strings.Contains(res.Error, "no shared runner") {
		t.Fatalf("a runner serving one agent: %+v", res)
	}
	cur := &api.MachineConcurrency{Limit: 3, InUse: 3, Waiting: 2, Source: "flag", Flag: 3, Ceiling: 64}
	var set []int
	r.node.Deps.Concurrency = func() *api.MachineConcurrency { return cur }
	r.node.Deps.SetConcurrency = func(n int) (*api.MachineConcurrency, error) {
		if n > 64 {
			return nil, errors.New("the limit must be between 1 and 64")
		}
		set = append(set, n)
		cur = &api.MachineConcurrency{Limit: n, InUse: 3, Waiting: 0, Source: "setting", Flag: 3, Ceiling: 64}
		return cur, nil
	}
	if res := r.run(t, "lead", api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 12}); !res.Denied || len(set) != 0 {
		t.Fatalf("an agent changed it: %+v", res)
	}
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI})
	if res.Concurrency == nil || res.Concurrency.Limit != 3 || res.Concurrency.Waiting != 2 || len(set) != 0 || !strings.Contains(res.Reply, `"limit":3`) {
		t.Fatalf("read: %+v", res)
	}
	// No owner check, or one that fails: reading works, changing does not.
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 12}); !res.Denied || len(set) != 0 {
		t.Fatalf("changed without an owner check: %+v", res)
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return errors.New("not the accepted owner") }
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 12}); !res.Denied || len(set) != 0 || !strings.Contains(res.Error, "accepted owner") {
		t.Fatalf("changed for an owner the computer did not accept: %+v", res)
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return nil }
	res = r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 12})
	if res.Concurrency == nil || res.Concurrency.Limit != 12 || res.Concurrency.Source != "setting" || len(set) != 1 {
		t.Fatalf("set: %+v", res)
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 99}); res.Error == "" || res.Concurrency != nil {
		t.Fatalf("out of range: %+v", res)
	}
	if res := r.run(t, "lead", api.SpawnRequest{CLI: api.InfoCLI}); res.Info == nil || res.Info.Concurrency == nil || res.Info.Concurrency.Limit != 12 {
		t.Fatalf("info: %+v", res.Info)
	}
}

func TestEverySpawnableCLIEnrollsWithoutWarmup(t *testing.T) {
	for _, name := range SpawnableCLIs {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.cli.err = errors.New("a warm-up must never run")
			res := r.run(t, "lead", api.SpawnRequest{CLI: name, Dir: "~/code/app"})
			if res.Error != "" || !harness.IsNewSession(res.SessionID) || r.cli.got.Prompt != "" || len(r.enrolled) != 1 || r.spawned != 1 {
				t.Fatalf("warm-up or missing enrollment: %+v", res)
			}
		})
	}
}

func TestForkRefusesAnUnstartedNewSession(t *testing.T) {
	r := newRig(t)
	r.node.Deps.NewHarness = func(string, harness.Options) (harness.Harness, error) { return forkCLI{r.cli}, nil }
	got := r.run(t, "lead", api.SpawnRequest{CLI: "codex", Dir: "~/code/app", ForkFrom: harness.NewSessionMarker()})
	if !got.Denied || !strings.Contains(got.Error, "first task") || len(r.enrolled) != 0 {
		t.Fatalf("forked a non-existent native session: %+v", got)
	}
}

type checkedForkCLI struct {
	forkCLI
	check func(context.Context, harness.Request) error
}

func (f checkedForkCLI) CheckFork(ctx context.Context, req harness.Request) error {
	return f.check(ctx, req)
}

func TestForkCapabilityRefusedBeforeEnrollment(t *testing.T) {
	r := newRig(t)
	// The policy resolves symlinks and Windows short names before preflight.
	wantDir, err := filepath.EvalSymlinks(filepath.Join(r.home, "code", "app"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	r.node.Deps.NewHarness = func(string, harness.Options) (harness.Harness, error) {
		return checkedForkCLI{forkCLI{r.cli}, func(_ context.Context, req harness.Request) error {
			checked++
			if !req.Fork || req.SessionID != "session-source" || req.Workdir != wantDir {
				t.Fatalf("preflight context: %+v; want directory %q", req, wantDir)
			}
			return harness.ErrForkUnsupported
		}}, nil
	}
	res := r.run(t, "lead", api.SpawnRequest{CLI: "kimi", Dir: "~/code/app", Name: "copy", ForkFrom: "session-source"})
	if !res.Denied || checked != 1 || len(r.enrolled) != 0 || r.spawned != 0 || r.cli.got.Prompt != "" {
		t.Fatalf("refusal: %+v checked=%d enrolled=%d", res, checked, len(r.enrolled))
	}
}

func TestOwnerAllowsOnlyExistingFolders(t *testing.T) {
	r := newRig(t)
	r.node.Policy.Dirs = []string{filepath.Join(r.home, "original")}
	calls := 0
	r.node.Deps.SetDirs = func(add []string) (api.MachineDirsChange, error) {
		calls++
		return api.MachineDirsChange{Dirs: append(append([]string(nil), r.node.Policy.Dirs...), add...), Changed: true}, nil
	}
	var ownerErr error
	r.node.Deps.OwnerCheck = func(context.Context) error { return ownerErr }
	for _, tc := range []struct {
		from string
		add  []string
	}{
		{"lead", []string{"~/code/app"}}, {AdminSender, nil}, {AdminSender, []string{"~/missing"}}, {AdminSender, []string{"~/code/app", "~/missing"}}, {AdminSender, []string{"/"}},
		{AdminSender, []string{"/."}}, {AdminSender, []string{"/tmp/.."}}, {AdminSender, []string{"~/.."}}, {AdminSender, []string{".."}}, {AdminSender, []string{`C:\.`}},
	} {
		res := r.run(t, tc.from, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: tc.add})
		if res.Error == "" || calls != 0 || (tc.from != AdminSender && !res.Denied) {
			t.Fatalf("invalid request changed scope: %+v", res)
		}
	}
	// The computer has not accepted the hub's owner: nothing changes.
	ownerErr = errors.New("this computer has not confirmed its owner")
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: []string{"~/code/./app"}}); !res.Denied || calls != 0 ||
		!strings.Contains(res.Error, "not confirmed") {
		t.Fatalf("unconfirmed owner widened scope: %+v", res)
	}
	r.node.Deps.OwnerCheck = nil
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: []string{"~/code/./app"}}); !res.Denied || calls != 0 {
		t.Fatalf("no owner check, yet scope widened: %+v", res)
	}
	ownerErr = nil
	r.node.Deps.OwnerCheck = func(context.Context) error { return ownerErr }
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: []string{"~/code/./app"}})
	if res.Dirs == nil || calls != 1 || len(res.Dirs.Dirs) != 2 || res.Dirs.Dirs[0] != filepath.Join(r.home, "original") || res.Dirs.Dirs[1] != "~/code/app" {
		t.Fatalf("only add: %+v", res)
	}
	info := r.run(t, "lead", api.SpawnRequest{CLI: api.InfoCLI})
	if info.Info == nil || len(info.Info.Dirs) != 2 {
		t.Fatalf("policy not applied immediately: %+v", info)
	}
}

// The machine node's runner environment carries its own credentials
// (MYCO_TOKEN, MYCO_CONFIG naming its profile). A session it starts, a
// handover's first turn or a fork check, gets none of them: the new agent
// gets only its own, from its own runner.
func TestStartedSessionsDoNotGetTheMachineNodesCredentials(t *testing.T) {
	nodeEnv := []string{"MYCO_TOKEN=node-secret-token", "MYCO_CONFIG=/home/u/.myco/agents/wsl-machine.yaml",
		"MYCO_ENROLL_TOKEN=node-enroll-secret", "MYCO_ADMIN_TOKEN=admin-secret", "MYCO_HUB=https://hub.test",
		"ANTHROPIC_BASE_URL=https://proxy.test", "PATH=/usr/bin"}
	check := func(what string, env []string) {
		t.Helper()
		got := map[string]string{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			got[k] = v // the last one wins, as in the process environment
		}
		for _, k := range []string{"MYCO_TOKEN", "MYCO_CONFIG", "MYCO_ENROLL_TOKEN", "MYCO_ADMIN_TOKEN"} {
			if v, ok := got[k]; !ok || v != "" {
				t.Errorf("%s: %s is %q, want it set empty (so an inherited one is not passed either)", what, k, v)
			}
		}
		if got["ANTHROPIC_BASE_URL"] != "https://proxy.test" || got["PATH"] != "/usr/bin" || got["MYCO_HUB"] != "https://hub.test" {
			t.Errorf("%s: the machine's other settings were dropped: %v", what, env)
		}
	}
	run := func(r *rig, req api.SpawnRequest) api.SpawnResult {
		t.Helper()
		b, _ := json.Marshal(req)
		out, err := r.node.Run(context.Background(), harness.Request{From: "lead", Body: string(b), Type: "task", Env: nodeEnv})
		if err != nil {
			t.Fatal(err)
		}
		var res api.SpawnResult
		_ = json.Unmarshal([]byte(out.Output), &res)
		return res
	}

	r := newRig(t)
	r.node.Deps.TakeOver = func(context.Context, Plan, api.SpawnRequest, string) (string, error) { return "docs", nil }
	if res := run(r, api.SpawnRequest{CLI: "codex", Dir: "~/code/app", Name: "docs", TakeOver: "myco_takeover_x", Brief: "handover"}); res.Error != "" {
		t.Fatalf("take-over: %+v", res)
	}
	check("a handover's first turn", r.cli.got.Env)

	r = newRig(t)
	var forkEnv []string
	r.node.Deps.NewHarness = func(string, harness.Options) (harness.Harness, error) {
		return checkedForkCLI{forkCLI{r.cli}, func(_ context.Context, req harness.Request) error {
			forkEnv = req.Env
			return harness.ErrForkUnsupported
		}}, nil
	}
	run(r, api.SpawnRequest{CLI: "kimi", Dir: "~/code/app", Name: "copy", ForkFrom: "session-source"})
	check("a fork check", forkEnv)
}
