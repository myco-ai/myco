package integration_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// Drive the public CLI entry point and the real HTTP/SQLite service together.
func TestWakeCLIEndToEnd(t *testing.T) {
	c := ctx(t)
	home := t.TempDir()
	h := startHub(t, filepath.Join(home, "hub.db"), app.DefaultMessagePolicy())
	actor := newCLI(t, h, filepath.Join(home, "agent.yaml"))
	actor.env["HOME"] = home
	actor.must(c, "agent", "register", "--name", "wake-cli-agent", "--harness", "inbox")
	// Subsequent calls must use the enrolled agent, not the admin credential.
	delete(actor.env, "MYCO_ADMIN_TOKEN")
	out := actor.must(c, "wake", "add", "--in", "1m", "--note", "Check the review")
	var added api.WakeResult
	if err := json.Unmarshal([]byte(out), &added); err != nil || added.Wake == nil {
		t.Fatalf("add: %s %v", out, err)
	}
	var list api.WakeList
	if err := json.Unmarshal([]byte(actor.must(c, "wake", "list")), &list); err != nil || len(list.Wakes) != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	out = actor.must(c, "wake", "run", added.Wake.ID)
	var fired api.WakeResult
	if err := json.Unmarshal([]byte(out), &fired); err != nil || fired.Run == nil || fired.Run.Outcome != "sent" {
		t.Fatalf("run: %s %v", out, err)
	}
	own := h.client(h.register(api.RegisterRequest{Name: "another-cli-agent"}))
	if _, err := own.ChangeWake(c, added.Wake.ID, "run", false); err == nil {
		t.Fatal("another agent ran the wake")
	}
	actor.must(c, "wake", "pause", added.Wake.ID)
	actor.must(c, "wake", "remove", added.Wake.ID)
}
