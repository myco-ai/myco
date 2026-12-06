package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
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

func TestWakeCoordinatorCLIEndToEnd(t *testing.T) {
	c := ctx(t)
	home := t.TempDir()
	h := startHub(t, filepath.Join(home, "hub.db"), app.DefaultMessagePolicy())
	coord := newCLI(t, h, filepath.Join(home, "coord.yaml"))
	coord.env["HOME"] = home
	coord.must(c, "agent", "register", "--name", "wake-coord", "--harness", "inbox")
	delete(coord.env, "MYCO_ADMIN_TOKEN")
	worker := h.client(h.register(api.RegisterRequest{Name: "wake-worker", Binding: api.Binding{Harness: "inbox", SessionID: "wake-worker"}}))
	admin := h.admin()
	token, e := admin.CreateConsoleToken(c, "owner-app")
	if e != nil {
		t.Fatal(e)
	}
	owner := h.client(token.Token)
	p, e := owner.CreateProject(c, api.CreateProjectRequest{Name: "wake-team"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = owner.PutProjectMember(c, p.Name, "wake-coord", api.ProjectMemberRequest{Role: ptr("coordinator")}); e != nil {
		t.Fatal(e)
	}
	if _, e = owner.PutProjectMember(c, p.Name, "wake-worker", api.ProjectMemberRequest{}); e != nil {
		t.Fatal(e)
	}
	var pending api.WakeResult
	out := coord.must(c, "wake", "add", "--agent", "wake-worker", "--project", p.Name, "--in", "45m", "--note", "Check the review")
	if e = json.Unmarshal([]byte(out), &pending); e != nil || pending.Status != "pending" || pending.Wake != nil {
		t.Fatalf("pending: %s %v", out, e)
	}
	if _, e = owner.DecideApproval(c, pending.ApprovalID, true); e != nil {
		t.Fatal(e)
	}
	var list api.WakeList
	if e = json.Unmarshal([]byte(coord.must(c, "wake", "list", "--project", p.Name)), &list); e != nil || len(list.Wakes) != 1 {
		t.Fatalf("list: %+v %v", list, e)
	}
	w := list.Wakes[0]
	if w.CreatedBy != "wake-coord" || w.Agent != "wake-worker" || w.Project != p.Name {
		t.Fatalf("creator: %+v", w)
	}
	var absent api.WakeList
	if e = json.Unmarshal([]byte(coord.must(c, "wake", "list", "--project", "another")), &absent); e != nil || len(absent.Wakes) != 0 {
		t.Fatalf("project filter: %+v %v", absent, e)
	}
	coord.must(c, "wake", "pause", w.ID)
	coord.must(c, "wake", "resume", w.ID)
	var fired api.WakeResult
	out = coord.must(c, "wake", "run", w.ID)
	if e = json.Unmarshal([]byte(out), &fired); e != nil || fired.Run == nil || fired.Run.Outcome != "sent" {
		t.Fatalf("run: %s %v", out, e)
	}
	inbox, e := worker.Pull(c, 10, 0)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, m := range inbox {
		if m.ID == fired.Run.MessageID {
			found = m.From == "wake-coord" && m.Project == p.Name
		}
	}
	if !found {
		t.Fatal("coordinator task absent from recipient inbox")
	}
	coord.must(c, "wake", "remove", w.ID)
	var denied api.WakeResult
	out = coord.must(c, "wake", "add", "--agent", "wake-worker", "--project", p.Name, "--in", "45m", "--note", "Another check-in")
	if e = json.Unmarshal([]byte(out), &denied); e != nil || denied.Status != "pending" {
		t.Fatalf("denial request: %s %v", out, e)
	}
	if _, e = owner.DecideApproval(c, denied.ApprovalID, false); e != nil {
		t.Fatal(e)
	}
	if _, e = owner.DecideApproval(c, denied.ApprovalID, true); e == nil {
		t.Fatal("denied approval applied")
	}
	list = api.WakeList{}
	if e = json.Unmarshal([]byte(coord.must(c, "wake", "list", "--project", p.Name)), &list); e != nil || len(list.Wakes) != 0 {
		t.Fatalf("denied created wake: %+v %v", list, e)
	}
	if _, e = owner.SetProjectCoordinatorAutomations(c, p.Name, true); e != nil {
		t.Fatal(e)
	}
	code, out, errText := coord.run(c, "wake", "add", "--agent", "wake-worker", "--project", p.Name, "--cron", "0 9 * * *", "--note", "Review progress", "--dry-run")
	if code != 10 {
		t.Fatalf("dry run exit %d: %s", code, errText)
	}
	if !strings.Contains(out, "dry_run") {
		t.Fatal(out)
	}
}
