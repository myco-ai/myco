package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/config"
)

// A project's coordinator may not change code in its session: the hook
// refuses with whom to hand it to. Its owner unlocks it for a while (and
// locks it again); stats count the unlock. Ordinary members pass.
func TestCoordinatorLimits(t *testing.T) {
	c := ctx(t)
	dir := isolatedHome(t)
	h := startHub(t, filepath.Join(dir, "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()

	coord := newCLI(t, h, filepath.Join(dir, "coord.yaml"))
	coord.env["HOME"] = dir
	coord.env["CLAUDE_CONFIG_DIR"] = filepath.Join(dir, "claude")
	coord.must(c, "agent", "register", "--name", "coord", "--harness", "claude-cloud", "--session-id", "coord-session")
	coord.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "coord-session"
	worker := newCLI(t, h, filepath.Join(dir, "worker.yaml"))
	worker.env["HOME"] = dir
	worker.must(c, "agent", "register", "--name", "worker", "--harness", "claude-cloud", "--session-id", "worker-session")
	worker.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "worker-session"

	if _, err := admin.CreateProject(c, api.CreateProjectRequest{Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	role := "coordinator"
	if _, err := admin.PutProjectMember(c, "demo", "coord", api.ProjectMemberRequest{Role: &role}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.PutProjectMember(c, "demo", "worker", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}

	repo := filepath.Join(dir, "code")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := func(tool, file string) string {
		b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "session_id": "local", "cwd": repo,
			"tool_input": map[string]any{"file_path": file, "command": "git commit -m x"}})
		return string(b)
	}
	hook := func(e *cliEnv, in string) string {
		t.Helper()
		var out, errb bytes.Buffer
		code := cli.Run(c, []string{"agent", "runtime", "coordinator-guard"}, strings.NewReader(in), &out, &errb, func(k string) string { return e.env[k] }, false)
		if code != 0 {
			t.Fatalf("hook: exit %d, stderr %q", code, errb.String())
		}
		return out.String()
	}
	denied := func(out string) string {
		t.Helper()
		var d struct {
			Out struct {
				Decision, Reason string
			} `json:"hookSpecificOutput"`
		}
		if out == "" {
			return ""
		}
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("hook output %q: %v", out, err)
		}
		var raw map[string]map[string]string
		_ = json.Unmarshal([]byte(out), &raw)
		if raw["hookSpecificOutput"]["permissionDecision"] != "deny" {
			t.Fatalf("not a denial: %s", out)
		}
		return raw["hookSpecificOutput"]["permissionDecisionReason"]
	}

	edit := payload("Edit", filepath.Join(repo, "main.go"))
	reason := denied(hook(coord, edit))
	if !strings.Contains(reason, "coordinators do not change the code") || !strings.Contains(reason, "myco agent pick --project demo") || !strings.Contains(reason, "worker") {
		t.Fatalf("reason: %q", reason)
	}
	if denied(hook(coord, payload("Bash", ""))) == "" {
		t.Fatal("git commit let through")
	}
	if got := hook(coord, payload("Write", filepath.Join(repo, "docs", "design", "plan.md"))); got != "" {
		t.Fatalf("design notes refused: %s", got)
	}
	if got := hook(worker, edit); got != "" {
		t.Fatalf("member refused: %s", got)
	}

	// Only the owner unlocks; the coordinator cannot lift its own limits.
	cfg, err := config.Load(coord.env["MYCO_CONFIG"])
	if err != nil {
		t.Fatal(err)
	}
	cc := h.client(cfg.Token)
	if _, err := cc.UnlockCoordinator(c, "demo", api.CoordinatorUnlockRequest{Agent: "coord", Seconds: 600}); !isCode(err, "permission_denied") {
		t.Fatalf("coordinator unlocked itself: %v", err)
	}
	if _, err := admin.UnlockCoordinator(c, "demo", api.CoordinatorUnlockRequest{Agent: "worker", Seconds: 600}); !isCode(err, "not_found") {
		t.Fatalf("unlocked a member: %v", err)
	}
	var g *api.CoordinatorGuard
	out := coord.must(c, "project", "coordinator", "unlock", "--name", "demo", "--agent", "coord", "--for", "30m", "--reason", "hotfix")
	var u api.CoordinatorUnlock
	if err := json.Unmarshal([]byte(out), &u); err != nil || !u.Active || u.By == "" || u.Reason != "hotfix" {
		t.Fatalf("unlock: %s %v", out, err)
	}
	g, err = cc.CoordinatorGuard(c)
	if err != nil || len(g.Projects) != 1 || g.Projects[0].UnlockedUntil == nil {
		t.Fatalf("guard: %+v %v", g, err)
	}
	if got := hook(coord, edit); got != "" {
		t.Fatalf("unlocked coordinator refused: %s", got)
	}
	// Runner turn: the role comes from the runner; the hub's unlock still counts.
	runnerEnv := &cliEnv{t: t, env: map[string]string{}}
	for k, v := range coord.env {
		runnerEnv.env[k] = v
	}
	delete(runnerEnv.env, "CLAUDE_CODE_REMOTE_SESSION_ID")
	runnerEnv.env["MYCO_RUNNER_HOLD"] = "1"
	runnerEnv.env["MYCO_COORDINATOR_GUARD"] = "demo"
	if got := hook(runnerEnv, edit); got != "" {
		t.Fatalf("unlocked runner turn refused: %s", got)
	}

	coord.must(c, "project", "coordinator", "lock", "--name", "demo", "--agent", "coord")
	if denied(hook(coord, edit)) == "" || denied(hook(runnerEnv, edit)) == "" {
		t.Fatal("locked again, still let through")
	}
	delete(runnerEnv.env, "MYCO_COORDINATOR_GUARD")
	if got := hook(runnerEnv, edit); got != "" {
		t.Fatalf("runner turn without the role refused: %s", got)
	}

	list := coord.must(c, "project", "coordinator", "unlocks", "--name", "demo")
	if !strings.Contains(list, `"hotfix"`) || !strings.Contains(list, `"active": false`) && !strings.Contains(list, `"active":false`) {
		t.Fatalf("unlocks: %s", list)
	}
	stats, err := cc.CoordinatorStats(c, "", "1d")
	if err != nil || stats.Unlocks != 1 || stats.UnlockedSeconds <= 0 {
		t.Fatalf("stats: %+v %v", stats, err)
	}
}
