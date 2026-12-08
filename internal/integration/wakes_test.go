package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWakeSelfDeliveryLimitsAndOwnerControls(t *testing.T) {
	c := ctx(t)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), projectAutomationClock{now})
	admin := h.admin()
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}, AllowFrom: []string{"requester"}}))
	other := h.client(h.register(api.RegisterRequest{Name: "other", Binding: api.Binding{Harness: "inbox", SessionID: "other"}}))
	in := api.WakeInput{Name: "Follow up", Note: "Check the pending review", Cron: "*/30 * * * *", Busy: "skip"}
	if _, e := worker.AddWake(c, "other", in, false); e == nil {
		t.Fatal("agent targeted another agent")
	}
	if _, e := worker.AddWake(c, "", in, true); e != nil {
		t.Fatal(e)
	}
	list, e := worker.Wakes(c, "")
	if e != nil || len(list.Wakes) != 0 {
		t.Fatalf("dry: %+v %v", list, e)
	}
	added, e := worker.AddWake(c, "", in, false)
	if e != nil {
		t.Fatal(e)
	}
	id := added.Wake.ID
	if added.Wake.Agent != "worker" || added.Wake.NextRunAt == nil {
		t.Fatalf("created: %+v", added)
	}
	if _, e = other.Wake(c, id); e == nil {
		t.Fatal("personal wake disclosed")
	}
	// Ordinary automation routes cannot mutate or impersonate a wake.
	if _, e = admin.UpdateAutomation(c, id, api.AutomationRequest{To: ptr("other")}); e == nil {
		t.Fatal("wake retargeted through automation")
	}
	autos, e := admin.Automations(c)
	if e != nil || len(autos) != 0 {
		t.Fatalf("wakes leaked into automations: %v %+v", e, autos)
	}
	fired, e := worker.ChangeWake(c, id, "run", false)
	if e != nil || fired.Run == nil || fired.Run.Outcome != "sent" {
		t.Fatalf("fire: %+v %v", fired, e)
	}
	got, e := worker.Pull(c, 10, 0)
	if e != nil || len(got) != 1 {
		t.Fatalf("pull: %+v %v", got, e)
	}
	if got[0].From != "worker" || got[0].To != "worker" || got[0].Automation != id || got[0].Type != "task" || !strings.Contains(got[0].Body, "own earlier note") {
		t.Fatalf("self identity: %+v", got)
	}
	if _, e = worker.ChangeWake(c, id, "run", true); e != nil {
		t.Fatal(e)
	}
	busy, e := worker.ChangeWake(c, id, "run", false)
	if e != nil || busy.Run.Error != "skipped: busy" {
		t.Fatalf("busy: %+v %v", busy, e)
	}
	if _, e = worker.Reply(c, got[0].ID, "Checked", false); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.ChangeWake(c, id, "pause", false); e != nil {
		t.Fatal(e)
	}
	paused, _ := worker.Wake(c, id)
	if paused.Enabled || paused.NextRunAt != nil {
		t.Fatalf("pause: %+v", paused)
	}
	if _, e = worker.ChangeWake(c, id, "resume", false); e != nil {
		t.Fatal(e)
	}
	// Concurrent creates cannot pass the enabled limit together.
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for range 14 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := worker.AddWake(c, "", in, false); e == nil {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if created != 9 {
		t.Fatalf("enabled limit: %d new", created)
	}
	// Queue mode permits explicit piling up, but cannot bypass the daily cap.
	db, e := sqlite.Open(h.db)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	repo := sqlite.NewAutomationRepo(db)
	a, e := repo.Get(c, id)
	if e != nil {
		t.Fatal(e)
	}
	a.SkipIfBusy, a.Inputs["wake_busy"] = false, "queue"
	if e = repo.Save(c, a); e != nil {
		t.Fatal(e)
	}
	for i := 1; i < 48; i++ {
		out, e := worker.ChangeWake(c, id, "run", false)
		if e != nil || out.Run.Outcome != "sent" {
			t.Fatalf("fire %d: %+v %v", i, out, e)
		}
	}
	for range 2 {
		out, e := worker.ChangeWake(c, id, "run", false)
		if e != nil || out.Run.Error != "skipped: daily limit" {
			t.Fatalf("cap: %+v %v", out, e)
		}
	}
	// Settings and quota/delivery counters are durable independently of run retention.
	agent, e := sqlite.NewAgentRepo(db).Get(c, "worker")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := sqlite.NewSettingRepo(db).Get(c, "wake-daily:"+agent.ID)
	if e != nil || !strings.Contains(raw, `"count":48`) {
		t.Fatalf("durable counter: %s %v", raw, e)
	}
}

func TestWakeSchedulesPolicyAndApproval(t *testing.T) {
	c := ctx(t)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), projectAutomationClock{now})
	admin := h.admin()
	tok, e := admin.CreateConsoleToken(c, "owner-app")
	if e != nil {
		t.Fatal(e)
	}
	owner := h.client(tok.Token)
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}}))
	// Bind explicit ownership, so a genuine member must approve.
	who, e := owner.Whoami(c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = admin.SetAgentOwner(c, "worker", who.Member.Name); e != nil {
		t.Fatal(e)
	}
	in := api.WakeInput{Note: "Remember the review", At: now.Add(5 * time.Minute).Format(time.RFC3339)}
	for _, bad := range []api.WakeInput{{Note: "x", At: now.Format(time.RFC3339)}, {Note: "x", At: now.Add(91 * 24 * time.Hour).Format(time.RFC3339)}, {Note: "x", Cron: "*/15 * * * *"}, {Note: "x", Cron: "0 * * * *", At: in.At}, {Note: "", Cron: "0 * * * *"}} {
		if _, e = worker.AddWake(c, "", bad, false); e == nil {
			t.Fatalf("accepted: %+v", bad)
		}
	}
	if _, e = worker.WakePolicy(c, "worker", ptr("allow"), false); e == nil {
		t.Fatal("agent set policy")
	}
	p, e := owner.WakePolicy(c, "worker", nil, false)
	if e != nil || p.Policy != "allow" {
		t.Fatalf("default: %+v %v", p, e)
	}
	if _, e = owner.WakePolicy(c, "worker", ptr("ask"), false); e != nil {
		t.Fatal(e)
	}
	req, e := worker.AddWake(c, "", in, false)
	if e != nil || req.Status != "pending" || req.Wake != nil || req.ApprovalID == "" {
		t.Fatalf("ask: %+v %v", req, e)
	}
	if _, e = owner.DecideApproval(c, req.ApprovalID, true); e != nil {
		t.Fatal(e)
	}
	list, e := worker.Wakes(c, "")
	if e != nil || len(list.Wakes) != 1 {
		t.Fatalf("approved: %+v %v", list, e)
	}
	// Re-deciding the same approval never adds a second wake.
	_, _ = owner.DecideApproval(c, req.ApprovalID, true)
	list, _ = worker.Wakes(c, "")
	if len(list.Wakes) != 1 {
		t.Fatal("approval replay")
	}
	id := list.Wakes[0].ID
	if _, e = owner.WakePolicy(c, "worker", ptr("off"), false); e != nil {
		t.Fatal(e)
	}
	if _, e = worker.AddWake(c, "", in, false); e == nil {
		t.Fatal("off create")
	}
	if _, e = worker.ChangeWake(c, id, "run", false); e == nil {
		t.Fatal("off manual run")
	}
	if _, e = owner.WakePolicy(c, "worker", ptr("allow"), false); e != nil {
		t.Fatal(e)
	}
	out, e := worker.ChangeWake(c, id, "run", false)
	if e != nil || out.Run.Outcome != "sent" {
		t.Fatalf("once: %+v %v", out, e)
	}
	out, e = worker.ChangeWake(c, id, "run", false)
	if e != nil || out.Run.Error != "skipped: once" {
		t.Fatalf("once replay: %+v %v", out, e)
	}
	// The scheduled path uses the same self delivery, and legacy rows stay automations.
	cron, e := worker.AddWake(c, "", api.WakeInput{Note: "Scheduled check", Cron: "0 * * * *", Busy: "queue"}, false)
	if e != nil {
		t.Fatal(e)
	}
	db, e := sqlite.Open(h.db)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`UPDATE automations SET next_run_at=1 WHERE id=?`, cron.Wake.ID); e != nil {
		t.Fatal(e)
	}
	h.h.Automations.RunDue(c)
	w, e := worker.Wake(c, cron.Wake.ID)
	if e != nil || w.LastRun == nil || w.LastRun.Outcome != "sent" {
		t.Fatalf("scheduled: %+v %v", w, e)
	}
	b, _ := json.Marshal(w)
	if strings.Contains(string(b), "Token") {
		t.Fatal("credential in wake response")
	}
}

func TestWakeProjectCoordinatorPauseOnly(t *testing.T) {
	c := ctx(t)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), projectAutomationClock{now})
	admin := h.admin()
	token, e := admin.CreateConsoleToken(c, "owner-app")
	if e != nil {
		t.Fatal(e)
	}
	owner := h.client(token.Token)
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}}))
	coord := h.client(h.register(api.RegisterRequest{Name: "coord", Binding: api.Binding{Harness: "inbox", SessionID: "coord"}}))
	p, e := owner.CreateProject(c, api.CreateProjectRequest{Name: "wake-project"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = owner.PutProjectMember(c, p.Name, "coord", api.ProjectMemberRequest{Role: ptr("coordinator")}); e != nil {
		t.Fatal(e)
	}
	if _, e = owner.PutProjectMember(c, p.Name, "worker", api.ProjectMemberRequest{}); e != nil {
		t.Fatal(e)
	}
	public, e := worker.AddWake(c, "", api.WakeInput{Note: "Review project", Project: p.Name, Cron: "0 * * * *"}, false)
	if e != nil {
		t.Fatal(e)
	}
	private, e := worker.AddWake(c, "", api.WakeInput{Note: "Personal reminder", InSec: 60}, false)
	if e != nil {
		t.Fatal(e)
	}
	list, e := coord.Wakes(c, "worker")
	if e != nil || len(list.Wakes) != 1 || list.Wakes[0].ID != public.Wake.ID {
		t.Fatalf("project visibility: %+v %v", list, e)
	}
	if _, e = coord.Wake(c, private.Wake.ID); e == nil {
		t.Fatal("coordinator saw personal wake")
	}
	if _, e = coord.ChangeWake(c, public.Wake.ID, "pause", false); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"resume", "run", "remove"} {
		if _, e = coord.ChangeWake(c, public.Wake.ID, action, false); e == nil {
			t.Fatalf("coordinator %s", action)
		}
	}
	if _, e = coord.AddWake(c, "worker", api.WakeInput{Note: "x", InSec: 60}, false); e == nil {
		t.Fatal("coordinator created for another agent")
	}
}

// The Hub's real scheduler, persisted SQLite state, HTTP DTO, inbox and reply
// chain all see an ordinary self-sent task; no runner protocol upgrade is needed.
func TestWakeStaleTaskAndBoundedBusyDeferralEndToEnd(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(map[bool]string{false: "stale", true: "active capped"}[active], func(t *testing.T) {
			c := ctx(t)
			initial := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
			clock := &cloudQuotaClock{}
			clock.at.Store(initial.UnixNano())
			path := filepath.Join(t.TempDir(), "hub.db")
			h := startHubWithClock(t, path, app.DefaultMessagePolicy(), clock)
			worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}, AllowFrom: []string{"worker"}}))
			old, err := worker.Send(c, api.SendRequest{To: "worker", Body: "unfinished earlier task"}, false)
			if err != nil {
				t.Fatal(err)
			}
			pending, err := worker.Pull(c, 10, 0)
			if err != nil || len(pending) != 1 {
				t.Fatalf("pull old: %+v %v", pending, err)
			}
			if err = worker.Ack(c, old.Message.ID); err != nil {
				t.Fatal(err)
			}
			now := initial.Add(2 * time.Hour)
			clock.at.Store(now.UnixNano())
			added, err := worker.AddWake(c, "", api.WakeInput{InSec: 60, Note: "follow up on the review", Busy: "skip"}, false)
			if err != nil {
				t.Fatal(err)
			}
			now = now.Add(time.Minute)
			clock.at.Store(now.UnixNano())
			db, err := sqlite.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mr := sqlite.NewMessageRepo(db)
			if active {
				if err = mr.TouchActive(c, old.Message.ID, now); err != nil {
					t.Fatal(err)
				}
			}
			h.h.Automations.RunDue(c)
			if active {
				w, err := worker.Wake(c, added.Wake.ID)
				if err != nil || w.SkippedCount != 1 || w.LastSkipReason != "busy" || w.LastRun.Outcome != "skipped" {
					t.Fatalf("deferred DTO: %+v %v", w, err)
				}
				inbox, err := worker.Pull(c, 10, 0)
				if err != nil || len(inbox) != 0 {
					t.Fatalf("sent while active: %+v %v", inbox, err)
				}
				now = now.Add(app.MaxWakeBusyDelay)
				clock.at.Store(now.UnixNano())
				if err = mr.TouchActive(c, old.Message.ID, now); err != nil {
					t.Fatal(err)
				}
				// Crossing the busy cap must not override owner policy Off.
				off := "off"
				if _, err = h.admin().WakePolicy(c, "worker", &off, false); err != nil {
					t.Fatal(err)
				}
				h.h.Automations.RunDue(c)
				blocked, err := worker.Wake(c, added.Wake.ID)
				if err != nil || blocked.LastSkipReason != "policy off" || blocked.SkippedCount != 2 {
					t.Fatalf("policy gate after busy cap: %+v %v", blocked, err)
				}
				if _, err = h.admin().WakePolicy(c, "worker", ptr("allow"), false); err != nil {
					t.Fatal(err)
				}
				now = now.Add(time.Minute)
				clock.at.Store(now.UnixNano())
				h.h.Automations.RunDue(c)
			}
			inbox, err := worker.Pull(c, 10, 0)
			if err != nil || len(inbox) != 1 {
				t.Fatalf("wake inbox: %+v %v", inbox, err)
			}
			m := inbox[0]
			if m.From != "worker" || m.To != "worker" || m.Type != "task" || m.Automation != added.Wake.ID || !strings.Contains(m.Body, "Scheduled by itself") {
				t.Fatalf("wake identity: %+v", m)
			}
			if err = worker.Ack(c, m.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = worker.Reply(c, m.ID, "followed up", false); err != nil {
				t.Fatal(err)
			}
			thread, err := worker.Thread(c, m.ThreadID)
			if err != nil || len(thread) < 2 {
				t.Fatalf("visible thread: %+v %v", thread, err)
			}
			saved, err := sqlite.NewAutomationRepo(db).Get(c, added.Wake.ID)
			if err != nil || saved.Enabled || saved.LastTask != m.ID {
				t.Fatalf("consumed: %+v %v", saved, err)
			}
			if active && saved.SkippedCount != 2 {
				t.Fatalf("persisted skip count: %+v", saved)
			}
			current, err := mr.Get(c, m.ID)
			if err != nil || current.Status != domain.StatusDone {
				t.Fatalf("runner-compatible reply: %+v %v", current, err)
			}
		})
	}
}
