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

// A wake is a task an agent sends itself: it shows in its owner's chat with
// the agent (and moves that chat up the list), nowhere else. While it waits
// for the agent to be free, that chat says so once, until it is delivered.
func TestWakeShowsInItsOwnersChat(t *testing.T) {
	c := ctx(t)
	start := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	clock := &cloudQuotaClock{}
	clock.at.Store(start.UnixNano())
	at := func(d time.Duration) time.Time {
		now := start.Add(d)
		clock.at.Store(now.UnixNano())
		return now
	}
	path := filepath.Join(t.TempDir(), "hub.db")
	h := startHubWithClock(t, path, app.DefaultMessagePolicy(), clock)
	owner := h.admin()
	member := func(name string) *client.Client {
		inv, err := owner.InviteMember(c, api.InviteRequest{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		p, err := h.client("").Pair(c, inv.Link[strings.Index(inv.Link, "/c/")+3:], name+"-mac")
		if err != nil {
			t.Fatal(err)
		}
		return h.client(p.Token)
	}
	bob, carol := member("bob"), member("carol")
	enr, err := bob.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "bob-", MaxUses: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: "bob-claude", Binding: api.Binding{Harness: "inbox", SessionID: "s"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	bot := h.client(res.Token)

	// bob gives it work; it is at it (busy) when its wake comes due.
	work, err := bob.ConsoleSend(c, api.SendRequest{To: "bob-claude", Body: "fix the build"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bot.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := bot.Ack(c, work.Message.ID); err != nil {
		t.Fatal(err)
	}
	added, err := bot.AddWake(c, "", api.WakeInput{Name: "check CI", InSec: 60, Note: "see whether CI passed", Busy: "skip"}, false)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	msgs := sqlite.NewMessageRepo(db)
	busyAt := func(d time.Duration) {
		t.Helper()
		if err := msgs.TouchActive(c, work.Message.ID, at(d)); err != nil {
			t.Fatal(err)
		}
		h.h.Automations.RunDue(c)
	}
	chat := func(cl *client.Client, person string) *api.Exchange {
		t.Helper()
		ex, err := cl.Exchanges(c, "bob-claude", "@console:"+person, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return ex
	}
	wakes := func(ex *api.Exchange) (n int) {
		for _, m := range ex.Messages {
			if m.From == "bob-claude" && m.To == "bob-claude" {
				n++
			}
		}
		return n
	}

	// Put off twice (it retries every minute): one line in bob's chat, the
	// same one, and nothing sent yet.
	for _, d := range []time.Duration{time.Minute, 2 * time.Minute} {
		busyAt(d)
		ex := chat(bob, "bob")
		if len(ex.DeferredWakes) != 1 || wakes(ex) != 0 {
			t.Fatalf("deferred at %v: %+v", d, ex)
		}
		dw := ex.DeferredWakes[0]
		if dw.ID != added.Wake.ID || dw.Name != "check CI" || !dw.Until.Equal(dw.Since.Add(app.MaxWakeBusyDelay)) {
			t.Fatalf("deferred wake: %+v", dw)
		}
	}
	since, err := bob.ExchangesSince(c, "bob-claude", "@console:bob", at(2*time.Minute).UnixMilli()-1)
	if err != nil || len(since.DeferredWakes) != 1 {
		t.Fatalf("deferred in a delta: %+v %v", since, err)
	}
	// Not in anyone else's chat with it.
	if ex := chat(carol, "carol"); len(ex.DeferredWakes) != 0 || len(ex.Messages) != 0 {
		t.Fatalf("carol's chat: %+v", ex)
	}

	// Free again: the wake goes out and takes the line's place.
	if _, err := bot.Reply(c, work.Message.ID, "fixed", false); err != nil {
		t.Fatal(err)
	}
	h.h.Automations.RunDue(c)
	at(3 * time.Minute)
	h.h.Automations.RunDue(c)
	ex := chat(bob, "bob")
	if len(ex.DeferredWakes) != 0 || wakes(ex) != 1 {
		t.Fatalf("delivered: %+v", ex)
	}
	w := ex.Messages[0]
	if w.Automation != added.Wake.ID || w.Type != "task" || !strings.Contains(w.Body, "see whether CI passed") {
		t.Fatalf("the newest is the wake: %+v", w)
	}
	since, err = bob.ExchangesSince(c, "bob-claude", "@console:bob", at(3*time.Minute).UnixMilli()-1000)
	if err != nil || wakes(since) != 1 || len(since.DeferredWakes) != 0 {
		t.Fatalf("delivered, delta: %+v %v", since, err)
	}
	for who, cl := range map[string]*client.Client{"carol": carol, "owner": owner} {
		if ex := chat(cl, who); wakes(ex) != 0 || len(ex.DeferredWakes) != 0 {
			t.Fatalf("%s sees bob's agent's wake: %+v", who, ex)
		}
	}
	// bob's chat with it is the newest pair, its last message the wake.
	pairs, err := bob.RecentGrouped(c, "pair", "me", "", "", "", "", 0, 0)
	if err != nil || len(pairs.Items) == 0 {
		t.Fatalf("pairs: %+v %v", pairs, err)
	}
	if top := pairs.Items[0]; top.Other != "@console:bob" || top.Node != "bob-claude" || top.Last.ID != w.ID {
		t.Fatalf("top pair: %+v", top)
	}
}
