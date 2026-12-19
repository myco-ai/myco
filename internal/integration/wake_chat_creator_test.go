package integration_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// chatHub is a hub with members bob and carol, each with an agent of their
// own (bob-claude, carol-coord), on a clock the test moves.
type chatHub struct {
	h            *hub
	path         string
	at           func(time.Duration) time.Time
	owner        *client.Client
	bob, carol   *client.Client
	bot, coord   *client.Client
	start        time.Time
	enrollMember func(m *client.Client, name string) *client.Client
}

func newChatHub(t *testing.T) *chatHub {
	t.Helper()
	c := ctx(t)
	x := &chatHub{start: time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)}
	clock := &cloudQuotaClock{}
	clock.at.Store(x.start.UnixNano())
	x.at = func(d time.Duration) time.Time {
		now := x.start.Add(d)
		clock.at.Store(now.UnixNano())
		return now
	}
	x.path = filepath.Join(t.TempDir(), "hub.db")
	x.h = startHubWithClock(t, x.path, app.DefaultMessagePolicy(), clock)
	x.owner = x.h.admin()
	member := func(name string) *client.Client {
		inv, err := x.owner.InviteMember(c, api.InviteRequest{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		p, err := x.h.client("").Pair(c, inv.Link[strings.Index(inv.Link, "/c/")+3:], name+"-mac")
		if err != nil {
			t.Fatal(err)
		}
		return x.h.client(p.Token)
	}
	x.enrollMember = func(m *client.Client, name string) *client.Client {
		prefix := name[:strings.Index(name, "-")+1]
		enr, err := m.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: prefix, MaxUses: 1}, false)
		if err != nil {
			t.Fatal(err)
		}
		res, err := x.h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: name, Binding: api.Binding{Harness: "inbox", SessionID: name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		return x.h.client(res.Token)
	}
	x.bob, x.carol = member("bob"), member("carol")
	x.bot = x.enrollMember(x.bob, "bob-claude")
	x.coord = x.enrollMember(x.carol, "carol-coord")
	return x
}

func (x *chatHub) chat(t *testing.T, cl *client.Client, person string) *api.Exchange {
	t.Helper()
	ex, err := cl.Exchanges(ctx(t), "bob-claude", "@console:"+person, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return ex
}

func wakeTasks(ex *api.Exchange) (ids []string) {
	for _, m := range ex.Messages {
		if m.From == "bob-claude" && m.To == "bob-claude" && m.Automation != "" {
			ids = append(ids, m.Automation)
		}
	}
	return ids
}

// wakeAnswers: what the agent said to its wake tasks in the chat (its
// replies, self-addressed with no automation of their own), by task.
func wakeAnswers(ex *api.Exchange) map[string]string {
	out := map[string]string{}
	for _, m := range ex.Messages {
		if m.From == "bob-claude" && m.To == "bob-claude" && m.Automation == "" && m.ReplyTo != "" {
			out[m.ReplyTo] = m.Body
		}
	}
	return out
}

// A wake a person set for an agent they do not own (through their
// coordinator agent) shows in their chat with it too, with its deferred
// line; the agent's own wakes stay its owner's. Nobody else sees either.
func TestWakeShowsInItsSettersChat(t *testing.T) {
	c := ctx(t)
	x := newChatHub(t)
	p, err := x.bob.CreateProject(c, api.CreateProjectRequest{Name: "team", Visibility: "team"})
	if err != nil {
		t.Fatal(err)
	}
	// carol's agent joins through her; bob makes it the coordinator.
	if _, err = x.carol.PutProjectMember(c, p.Name, "carol-coord", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err = x.bob.PutProjectMember(c, p.Name, "carol-coord", api.ProjectMemberRequest{Role: ptr("coordinator")}); err != nil {
		t.Fatal(err)
	}
	if _, err = x.bob.PutProjectMember(c, p.Name, "bob-claude", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}

	// bob's agent is at work (busy) when the wakes come due.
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
	set, err := x.coord.AddWake(c, "bob-claude", api.WakeInput{Name: "standup", Project: p.Name, InSec: 60, Note: "post your status", Busy: "skip"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if set.Status == "pending" {
		if _, err = x.bob.DecideApproval(c, set.ApprovalID, true); err != nil {
			t.Fatal(err)
		}
	}
	list, err := x.coord.Wakes(c, "bob-claude")
	if err != nil || len(list.Wakes) != 1 || list.Wakes[0].CreatedBy != "carol-coord" {
		t.Fatalf("carol's wake: %+v %v", list, err)
	}
	carolWake := list.Wakes[0].ID
	own, err := x.bot.AddWake(c, "", api.WakeInput{Name: "check CI", InSec: 60, Note: "see whether CI passed", Busy: "skip"}, false)
	if err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.Open(x.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	msgs := sqlite.NewMessageRepo(db)
	if err := msgs.TouchActive(c, work.Message.ID, x.at(time.Minute)); err != nil {
		t.Fatal(err)
	}
	x.h.h.Automations.RunDue(c)

	// Both put off: bob (the owner) is told of both, carol only of hers.
	if ex := x.chat(t, x.bob, "bob"); len(ex.DeferredWakes) != 2 {
		t.Fatalf("bob's deferred: %+v", ex.DeferredWakes)
	}
	ex := x.chat(t, x.carol, "carol")
	if len(ex.DeferredWakes) != 1 || ex.DeferredWakes[0].ID != carolWake || len(wakeTasks(ex)) != 0 {
		t.Fatalf("carol's deferred: %+v", ex)
	}
	since, err := x.carol.ExchangesSince(c, "bob-claude", "@console:carol", x.at(time.Minute).UnixMilli()-1)
	if err != nil || len(since.DeferredWakes) != 1 || since.DeferredWakes[0].ID != carolWake {
		t.Fatalf("carol's deferred in a delta: %+v %v", since, err)
	}

	// Free: both go out.
	if _, err := x.bot.Reply(c, work.Message.ID, "fixed", false); err != nil {
		t.Fatal(err)
	}
	// (one at a time: the agent finishes each before the next goes out)
	for d := 2 * time.Minute; d <= 4*time.Minute; d += time.Minute {
		x.at(d)
		x.h.h.Automations.RunDue(c)
		got, err := x.bot.Pull(c, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range got {
			// Pull consumes informational notices; only wake tasks need replies.
			if m.Type != "task" {
				continue
			}
			if _, err := x.bot.Reply(c, m.ID, "done", false); err != nil {
				t.Fatal(err)
			}
		}
	}

	bobEx := x.chat(t, x.bob, "bob")
	bobs := wakeTasks(bobEx)
	if len(bobs) != 2 {
		t.Fatalf("bob sees both wakes: %v", bobs)
	}
	// With what the agent answered each (not only the task).
	if got := wakeAnswers(bobEx); len(got) != 2 {
		t.Fatalf("bob sees the agent's answers to both wakes: %v", got)
	}
	ex = x.chat(t, x.carol, "carol")
	if got := wakeTasks(ex); len(got) != 1 || got[0] != carolWake || len(ex.DeferredWakes) != 0 {
		t.Fatalf("carol sees her wake only: %v %+v", got, ex.DeferredWakes)
	}
	if got := wakeAnswers(ex); len(got) != 1 {
		t.Fatalf("carol sees the answer to her wake only: %v", got)
	}
	for _, m := range ex.Messages {
		if m.Automation == own.Wake.ID {
			t.Fatal("carol sees the agent's own wake")
		}
	}
	since, err = x.carol.ExchangesSince(c, "bob-claude", "@console:carol", x.start.Add(90*time.Second).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if got := wakeTasks(since); len(got) != 1 || got[0] != carolWake {
		t.Fatalf("carol's delta: %v", got)
	}
	// Nobody else: not the hub owner's chat, nor carol reading another pair.
	if ex := x.chat(t, x.owner, "admin"); len(wakeTasks(ex)) != 0 || len(ex.DeferredWakes) != 0 {
		t.Fatalf("someone else sees the wakes: %+v", ex)
	}
	if _, err := x.carol.Exchanges(c, "bob-claude", "@console:bob", 0, 50); err == nil {
		t.Fatal("carol read bob's chat")
	}
}

// A skip-if-busy automation skipped because its last task is unfinished is
// one line in its owner's chat with the agent (the latest skip), until a
// later run is sent; nobody else sees it, and nothing is sent to the agent.
func TestBusySkippedAutomationShowsInItsOwnersChat(t *testing.T) {
	c := ctx(t)
	x := newChatHub(t)
	yes := true
	name, to, body := "nightly report", "bob-claude", "write the report"
	created, err := x.bob.CreateAutomation(c, api.AutomationRequest{Name: &name, To: &to, Body: &body, SkipIfBusy: &yes,
		Schedule: &api.AutomationSchedule{Cron: "0 3 * * *"}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Automation.ID
	run := func(d time.Duration, want string) *api.AutomationRun {
		t.Helper()
		x.at(d)
		r, err := x.bob.RunAutomation(c, id)
		if err != nil || r.Outcome != want {
			t.Fatalf("run at %v: %+v %v", d, r, err)
		}
		return r
	}
	first := run(0, "sent")
	if ex := x.chat(t, x.bob, "bob"); len(ex.SkippedAutomations) != 0 {
		t.Fatalf("nothing skipped yet: %+v", ex.SkippedAutomations)
	}
	if _, err := x.bot.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := x.bot.Ack(c, first.MessageID); err != nil {
		t.Fatal(err)
	}
	run(time.Minute, "skipped")
	last := run(2*time.Minute, "skipped")

	ex := x.chat(t, x.bob, "bob")
	if len(ex.SkippedAutomations) != 1 {
		t.Fatalf("one line: %+v", ex.SkippedAutomations)
	}
	sk := ex.SkippedAutomations[0]
	if sk.ID != id || sk.Name != name || !sk.At.Equal(last.At) || sk.Reason == "" {
		t.Fatalf("the latest skip: %+v (last run %+v)", sk, last)
	}
	tasks := 0
	for _, m := range ex.Messages {
		if m.Automation == id {
			tasks++
		}
	}
	if tasks != 1 {
		t.Fatalf("the skips sent nothing: %d tasks", tasks)
	}
	since, err := x.bob.ExchangesSince(c, "bob-claude", "@console:bob", x.at(2*time.Minute).UnixMilli())
	if err != nil || len(since.SkippedAutomations) != 1 {
		t.Fatalf("in a delta: %+v %v", since, err)
	}
	for who, cl := range map[string]*client.Client{"carol": x.carol, "admin": x.owner} {
		if ex := x.chat(t, cl, who); len(ex.SkippedAutomations) != 0 {
			t.Fatalf("%s sees bob's skip: %+v", who, ex.SkippedAutomations)
		}
	}

	// Done: the next run is sent, and the line is gone.
	if _, err := x.bot.Reply(c, first.MessageID, "done", false); err != nil {
		t.Fatal(err)
	}
	run(3*time.Minute, "sent")
	if ex := x.chat(t, x.bob, "bob"); len(ex.SkippedAutomations) != 0 {
		t.Fatalf("gone once sent: %+v", ex.SkippedAutomations)
	}
}
