package integration_test

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// A wake that comes due while its agent is busy on a task: queued at once
// by default (like a person's message), steered into that task with
// --busy steer (a task when it is not busy), and put off with --busy skip,
// as before.
func TestWakeWhileBusyQueuesSteersOrSkips(t *testing.T) {
	c := ctx(t)
	x := newChatHub(t)
	work, err := x.bob.ConsoleSend(c, api.SendRequest{To: "bob-claude", Body: "fix the build"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.bot.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := x.bot.Ack(c, work.Message.ID); err != nil {
		t.Fatal(err)
	}
	add := func(name, busy string) *api.Wake {
		t.Helper()
		r, err := x.bot.AddWake(c, "", api.WakeInput{Name: name, InSec: 60, Note: name + " note", Busy: busy}, false)
		if err != nil || r.Wake == nil {
			t.Fatalf("add %s: %+v %v", name, r, err)
		}
		return r.Wake
	}
	queued, steered, skipped := add("queued", ""), add("steered", "steer"), add("skipped", "skip")
	for w, want := range map[*api.Wake]string{queued: "queue", steered: "steer", skipped: "skip"} {
		if w.Busy != want {
			t.Fatalf("%s busy = %q, want %q", w.Name, w.Busy, want)
		}
	}

	db, err := sqlite.Open(x.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.NewMessageRepo(db).TouchActive(c, work.Message.ID, x.at(time.Minute)); err != nil {
		t.Fatal(err)
	}
	x.h.h.Automations.RunDue(c)

	last := func(w *api.Wake) *api.AutomationRun {
		t.Helper()
		got, err := x.bot.Wake(c, w.ID)
		if err != nil || got.LastRun == nil {
			t.Fatalf("wake %s: %+v %v", w.Name, got, err)
		}
		return got.LastRun
	}
	// queue: in its inbox now, a task, though it is busy.
	if r := last(queued); r.Outcome != "sent" {
		t.Fatalf("queued while busy: %+v", r)
	}
	inbox, err := x.bot.Pull(c, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	var task, steer *api.Message
	for i, m := range inbox {
		switch m.Automation {
		case queued.ID:
			task = &inbox[i]
		case steered.ID:
			steer = &inbox[i]
		case skipped.ID:
			t.Fatalf("the skip wake was delivered while busy: %+v", m)
		}
	}
	if task == nil || task.Type != "task" || task.From != "bob-claude" || task.To != "bob-claude" || !strings.Contains(task.Body, "queued note") {
		t.Fatalf("queued wake: %+v (inbox %+v)", task, inbox)
	}
	// steer: into the task it is at, from itself.
	if r := last(steered); r.Outcome != "sent" {
		t.Fatalf("steered while busy: %+v", r)
	}
	if steer == nil || steer.Type != "steer" || steer.ReplyTo != work.Message.ID || steer.From != "bob-claude" || !strings.Contains(steer.Body, "steered note") {
		t.Fatalf("steer wake: %+v", steer)
	}
	steers, err := x.bot.Steers(c, work.Message.ID, false)
	if err != nil || len(steers) != 1 || steers[0].Automation != steered.ID {
		t.Fatalf("the task's steers: %+v %v", steers, err)
	}
	// skip: put off, as before, with its deferred line in bob's chat.
	if r := last(skipped); r.Outcome != "skipped" || !strings.Contains(r.Error, "busy") {
		t.Fatalf("skip while busy: %+v", r)
	}
	if ex := x.chat(t, x.bob, "bob"); len(ex.DeferredWakes) != 1 || ex.DeferredWakes[0].ID != skipped.ID {
		t.Fatalf("deferred: %+v", ex.DeferredWakes)
	}

	// Idle: a steer wake is a normal task.
	for _, id := range []string{work.Message.ID, task.ID} {
		if _, err := x.bot.Reply(c, id, "done", false); err != nil {
			t.Fatal(err)
		}
	}
	// (free now, the put-off wake goes out; it finishes that too)
	x.at(2 * time.Minute)
	x.h.h.Automations.RunDue(c)
	if r := last(skipped); r.Outcome != "sent" {
		t.Fatalf("skip wake once free: %+v", r)
	}
	if _, err := x.bot.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := x.bot.Reply(c, last(skipped).MessageID, "done", false); err != nil {
		t.Fatal(err)
	}
	idle := add("idle steer", "steer")
	x.at(3 * time.Minute)
	x.h.h.Automations.RunDue(c)
	inbox, err = x.bot.Pull(c, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range inbox {
		if m.Automation == idle.ID {
			found = m.Type == "task" && m.ReplyTo == ""
		}
	}
	if !found {
		t.Fatalf("idle steer wake as a task: %+v", inbox)
	}

	// Editing in place changes the busy policy, or keeps it when the edit
	// does not name one.
	later := add("later", "skip")
	edited, err := x.bob.EditWake(c, later.ID, api.WakeInput{Name: "later", Note: "later note", InSec: 120, Busy: "steer"}, false)
	if err != nil || edited.Wake == nil || edited.Wake.Busy != "steer" {
		t.Fatalf("edit to steer: %+v %v", edited, err)
	}
	edited, err = x.bob.EditWake(c, later.ID, api.WakeInput{Name: "later", Note: "later note, again", InSec: 120}, false)
	if err != nil || edited.Wake == nil || edited.Wake.Busy != "steer" {
		t.Fatalf("edit keeps steer: %+v %v", edited, err)
	}
}
