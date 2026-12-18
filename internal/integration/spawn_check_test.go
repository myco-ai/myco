package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/testutil"
)

// A coordinator asks a computer what it can run, and agent spawn checks
// --model and --effort against that before anything starts; the effort
// asked for becomes the new agent's run setting.
func TestMachineInfoAndSpawnModelEffortChecks(t *testing.T) {
	testutil.NeedsPOSIXShell(t) // fakeClaude
	home := isolatedHome(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CLAUDE_LOG", filepath.Join(t.TempDir(), "claude.log"))
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	link, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{Kind: "link", AllowFrom: []string{"lead"}, MaxUses: 1, TTLSeconds: 3600}, false)
	if err != nil {
		t.Fatal(err)
	}
	lead := newCLI(t, h, filepath.Join(home, "lead.yaml"))
	lead.must(c, "agent", "register", "--name", "lead")
	box := newCLI(t, h, filepath.Join(home, ".myco", "config.yaml"))
	delete(box.env, "MYCO_HUB")
	delete(box.env, "MYCO_ADMIN_TOKEN")
	box.env["PATH"] = os.Getenv("PATH")
	box.must(c, "machine", "join", "--link", link.JoinURL, "--machine", "box", "--no-service")
	rctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); box.run(rctx, "runner", "start", "--all", "--log-level", "error") }()
	t.Cleanup(func() { stop(); <-done })

	out := lead.must(c, "machine", "info", "--on", "box", "--timeout", "30s")
	var info struct {
		MachineNode string          `json:"machine_node"`
		MaxAccess   string          `json:"max_access"`
		Dirs        []string        `json:"dirs"`
		AIs         []api.MachineAI `json:"ais"`
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatalf("machine info: %s", out)
	}
	var claude *api.MachineAI
	for i, a := range info.AIs {
		if a.State == "missing" {
			t.Fatalf("machine info listed a missing CLI without --all: %+v", a)
		}
		if a.CLI == "claude" {
			claude = &info.AIs[i]
		}
	}
	if info.MachineNode != "box-machine" || info.MaxAccess != "workspace" || !slices.Equal(info.Dirs, []string{"~"}) || claude == nil {
		t.Fatalf("machine info: %s", out)
	}
	var ids []string
	for _, m := range claude.Models {
		ids = append(ids, m.ID)
	}
	if !slices.Contains(ids, "opus") || !slices.Contains(ids, "sonnet") {
		t.Fatalf("claude models: %v", ids)
	}

	// A model the machine does not list, and an effort the CLI does not
	// take, fail before anything is started.
	code, _, errOut := lead.run(c, "agent", "spawn", "--on", "box", "--dir", proj, "--model", "gpt-9", "--timeout", "30s")
	if code != cli.ExitUsage || !strings.Contains(errOut, "does not list model") || !strings.Contains(errOut, "gpt-9") || !strings.Contains(errOut, "opus") {
		t.Fatalf("spawn with an unlisted model: exit %d %s", code, errOut)
	}
	code, _, errOut = lead.run(c, "agent", "spawn", "--on", "box", "--dir", proj, "--effort", "turbo", "--timeout", "30s")
	if code != cli.ExitUsage || !strings.Contains(errOut, "low, medium, high") {
		t.Fatalf("spawn with an unknown effort: exit %d %s", code, errOut)
	}
	if as, err := h.admin().ListAgents(c, "", false, "machine=box"); err != nil || len(as) != 1 {
		t.Fatalf("a refused spawn started something: %v %+v", err, as)
	}

	// A listed model (or a full Claude name) with an effort: the agent
	// starts, and its run settings carry both.
	out = lead.must(c, "agent", "spawn", "--on", "box", "--dir", proj, "--name", "rev", "--model", "opus", "--effort", "high", "--timeout", "30s")
	var sp struct {
		Result  api.SpawnResult
		Checked bool
	}
	if err := json.Unmarshal([]byte(out), &sp); err != nil || sp.Result.Agent != "box-rev" || sp.Result.Effort != "high" || !sp.Checked {
		t.Fatalf("spawn: %v %s", err, out)
	}
	a, err := h.admin().GetAgent(c, "box-rev")
	if err != nil || a.RunSettings == nil || a.RunSettings.Effort != "high" || a.RunSettings.Model != "opus" {
		t.Fatalf("spawned agent's run settings: %v %+v", err, a)
	}
	lead.must(c, "agent", "spawn", "--on", "box", "--dir", proj, "--name", "rev2", "--model", "claude-opus-4-1", "--timeout", "30s")
}
