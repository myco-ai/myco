package integration_test

import (
	"encoding/json"
	"os"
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
	var note api.WakeNote
	if out = actor.must(c, "wake", "get", "--id", added.Wake.ID); json.Unmarshal([]byte(out), &note) != nil || note.Note != "Check the review" || note.ID != added.Wake.ID {
		t.Fatalf("get: %s", out)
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
	var runs api.WakeRuns
	if out = actor.must(c, "wake", "runs", added.Wake.ID); json.Unmarshal([]byte(out), &runs) != nil || len(runs.Runs) != 1 || runs.Runs[0].Outcome != "sent" {
		t.Fatalf("runs: %s", out)
	}
	// Edit is for people: the agent is refused, its owner (here the admin) edits,
	// and what is left out stays as it was.
	if code, _, _ := actor.run(c, "wake", "edit", added.Wake.ID, "--note", "Changed"); code == 0 {
		t.Fatal("an agent edited its wake in place")
	}
	tokenFile := filepath.Join(home, "admin.token")
	if err := os.WriteFile(tokenFile, []byte(adminToken), 0o600); err != nil {
		t.Fatal(err)
	}
	out = actor.must(c, "wake", "edit", added.Wake.ID, "--admin-token-file", tokenFile, "--name", "Look again", "--cron", "0 9 * * *")
	var edited api.WakeResult
	if err := json.Unmarshal([]byte(out), &edited); err != nil || edited.Wake == nil || edited.Wake.Name != "Look again" || edited.Wake.Note != "Check the review" || edited.Wake.Cron != "0 9 * * *" || edited.Wake.At != nil {
		t.Fatalf("edit: %s %v", out, err)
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
	if code, _, _ := coord.run(c, "wake", "get", "--id", w.ID); code != 3 {
		t.Fatalf("coordinator read member-only instructions: %d", code)
	}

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
	code, _, runError := coord.run(c, "wake", "run", w.ID)
	if code != 4 {
		t.Fatalf("coordinator forced a member wake: %d %s", code, runError)
	}
	memberRun, runErr := worker.ChangeWake(c, w.ID, "run", false)
	if runErr != nil {
		t.Fatal(runErr)
	}
	encoded, encodeErr := json.Marshal(memberRun)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	out = string(encoded)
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
			found = m.From == "wake-worker" && m.To == "wake-worker" && m.Project == p.Name && strings.Contains(m.Body, "Set up for you by coordinator wake-coord (project wake-team)") && !strings.Contains(m.Body, "own earlier note")
		}
	}
	if !found {
		t.Fatal("member self wake absent from recipient inbox")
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
	dryCode, dryOut, errText := coord.run(c, "wake", "add", "--agent", "wake-worker", "--project", p.Name, "--cron", "0 9 * * *", "--note", "Review progress", "--dry-run")
	if dryCode != 10 {
		t.Fatalf("dry run exit %d: %s", dryCode, errText)
	}
	if !strings.Contains(dryOut, "dry_run") {
		t.Fatal(dryOut)
	}
}
