package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/testutil"
)

// A project's coordinator is told its role when one of the project's tasks
// reaches it (inbox wait, inbox pull, message ack); a plain member, and the
// coordinator on a task outside the project, are not.
func TestCoordinatorRoleHint(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	hub := newHub(t)
	admin := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(home, "admin.yaml")}}
	agent := func(name string) *harnessT {
		h := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(home, name+".yaml")}}
		if code, _, e := h.run("agent", "register", "--name", name); code != 0 {
			t.Fatalf("register %s: %s", name, e)
		}
		return h
	}
	must := func(h *harnessT, args ...string) map[string]any {
		t.Helper()
		code, out, e := h.run(append(args, "--format", "json")...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", args, code, out, e)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return v
	}
	lead, worker, sender := agent("lead"), agent("worker"), agent("sender")
	for _, args := range [][]string{
		{"project", "create", "--name", "web", "--goal", "ship the site"},
		{"project", "add", "--name", "web", "--agent", "lead", "--role", "coordinator"},
		{"project", "add", "--name", "web", "--agent", "worker", "--note", "frontend"},
		{"project", "add", "--name", "web", "--agent", "sender"},
	} {
		if code, _, e := admin.run(args...); code != 0 {
			t.Fatalf("%v: %s", args, e)
		}
	}
	send := func(to string, project bool) string {
		args := []string{"message", "send", "--to", to, "--body", "build the pricing page"}
		if project {
			args = append(args, "--project", "web")
		}
		var sent struct {
			Message api.Message `json:"message"`
		}
		b, _ := json.Marshal(must(sender, args...))
		_ = json.Unmarshal(b, &sent)
		return sent.Message.ID
	}
	hint := func(v map[string]any) string { s, _ := v["role_hint"].(string); return s }

	id := send("lead", true)
	if h := hint(must(lead, "inbox", "wait", "--timeout", "5s")); !strings.Contains(h, "You coordinate project web") {
		t.Fatalf("inbox wait: role_hint %q", h)
	}
	if h := hint(must(lead, "inbox", "pull")); !strings.Contains(h, "hand each part to the member") {
		t.Fatalf("inbox pull: role_hint %q", h)
	}
	if h := hint(must(lead, "message", "ack", "--id", id)); !strings.Contains(h, "myco project roster --name web") {
		t.Fatalf("message ack: role_hint %q", h)
	}
	must(lead, "message", "done", "--id", id)

	// Outside the project: nothing.
	id = send("lead", false)
	must(lead, "inbox", "pull")
	if h := hint(must(lead, "message", "ack", "--id", id)); h != "" {
		t.Fatalf("a task outside the project: role_hint %q", h)
	}
	// A plain member: nothing.
	id = send("worker", true)
	if h := hint(must(worker, "inbox", "pull")); h != "" {
		t.Fatalf("a member: role_hint %q", h)
	}
	if h := hint(must(worker, "message", "ack", "--id", id)); h != "" {
		t.Fatalf("a member's ack: role_hint %q", h)
	}
}

// inbox wait keeps the myco skill the agent CLIs read current: one myco
// wrote is brought up to this version, one written by hand is left alone
// and named, and an up-to-date one says nothing.
func TestInboxWaitRefreshesSkill(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	hub := newHub(t)
	h := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(home, "a.yaml"), "HOME": home}}
	if code, _, e := h.run("agent", "register", "--name", "a"); code != 0 {
		t.Fatalf("register: %s", e)
	}
	claude := filepath.Join(home, ".claude", "skills", "myco", "SKILL.md")
	codex := filepath.Join(home, ".codex", "skills", "myco", "SKILL.md")
	for path, body := range map[string]string{
		claude: "---\nname: myco\n---\n" + skillMarker + "\nan old skill\n",
		codex:  "my own notes on myco\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wait := func() string {
		code, out, stderr := h.run("inbox", "wait", "--timeout", "1ms", "--format", "json")
		if code != ExitTimeout {
			t.Fatalf("wait: %d %s %s", code, out, stderr)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(stderr), &v); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
		s, _ := v["skill_hint"].(string)
		return s
	}
	hint := wait()
	if b, _ := os.ReadFile(claude); string(b) != installedSkill() {
		t.Fatalf("the skill myco wrote was not refreshed:\n%s", b)
	}
	if b, _ := os.ReadFile(codex); string(b) != "my own notes on myco\n" {
		t.Fatalf("a hand-written skill was replaced: %s", b)
	}
	if !strings.Contains(hint, "Updated the myco skill at "+claude) || !strings.Contains(hint, codex+" is not this myco's") {
		t.Fatalf("skill_hint: %q", hint)
	}
	// Once current (and the hand-written one gone), nothing more is said.
	if err := os.Remove(codex); err != nil {
		t.Fatal(err)
	}
	if hint := wait(); hint != "" {
		t.Fatalf("skill_hint with nothing to say: %q", hint)
	}
}
