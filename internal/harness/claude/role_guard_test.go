package claude

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

// A coordinator's Claude Code runs myco's guard before edits and Bash,
// from the private settings file, even without a provider or a task.
func TestCoordinatorGuardHookInSettings(t *testing.T) {
	h, _ := New(harness.Options{Binary: "claude"})
	c := h.(*claude)
	req := harness.Request{Prompt: "x", Workdir: t.TempDir(), RoleGuard: &harness.RoleGuard{Project: "demo", Hook: "myco agent runtime coordinator-guard"}}
	proc, clean, err := c.process(req, false)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	i := slices.Index(proc.Args, "--settings")
	if i < 0 {
		t.Fatalf("no settings: %v", proc.Args)
	}
	b, err := os.ReadFile(proc.Args[i+1])
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	pre := s.Hooks["PreToolUse"]
	if len(pre) != 1 || pre[0].Matcher != harness.GuardToolMatcher || len(pre[0].Hooks) != 1 || pre[0].Hooks[0].Command != "myco agent runtime coordinator-guard" {
		t.Fatalf("hooks: %s", b)
	}

	req.RoleGuard = nil
	proc, clean2, err := c.process(req, false)
	if err != nil {
		t.Fatal(err)
	}
	defer clean2()
	if slices.Contains(proc.Args, "--settings") {
		t.Fatal("settings without a reason")
	}
}
