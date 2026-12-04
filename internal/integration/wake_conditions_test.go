package integration_test

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

func TestWakeConditionEdgesCooldownAndRunnerFencing(t *testing.T) {
	c := ctx(t)
	clock := &cloudQuotaClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), clock)
	worker, _ := commandWatcher(t, h, t.TempDir())
	cooldown := 300
	in := api.WakeInput{Note: "Review the build", Command: "echo ready", EverySec: 60, CooldownSec: &cooldown, Busy: "queue"}
	added, err := worker.AddWake(c, "", in, false)
	if err != nil {
		t.Fatal(err)
	}
	id := added.Wake.ID
	watches, err := worker.Watches(c, "command-watcher", "", false)
	if err != nil || len(watches) != 1 || !watches[0].Standing || watches[0].AutomationID != id {
		t.Fatalf("standing: %+v %v", watches, err)
	}
	wid := watches[0].ID
	check := func(matched bool, delay time.Duration) *api.Wake {
		t.Helper()
		clock.at.Add(int64(delay))
		claim, err := worker.ClaimWatch(c, wid, "runner-1")
		if err != nil {
			t.Fatal(err)
		}
		exit := 1
		if matched {
			exit = 0
		}
		req := api.WatchCheckRequest{Runner: "runner-1", CheckID: claim.ClaimID, ExitCode: exit, Result: "details\nready token=do-not-store"}
		reported, err := worker.CheckWatch(c, wid, req)
		if err != nil {
			t.Fatal(err)
		}
		if reported.State != "watching" || strings.Contains(reported.LastResult, "do-not-store") {
			t.Fatalf("standing check: %+v", reported)
		}
		if _, err = worker.CheckWatch(c, wid, req); err != nil {
			t.Fatal("duplicate check", err)
		}
		out, err := worker.Wake(c, id)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := check(false, 0); got.LastRun != nil {
		t.Fatalf("false fired: %+v", got)
	}
	first := check(true, time.Minute)
	if first.LastRun == nil || first.LastRun.Outcome != "sent" {
		t.Fatalf("edge: %+v", first)
	}
	if got := check(true, time.Minute); got.LastRun.ID != first.LastRun.ID {
		t.Fatal("true→true fired")
	}
	check(false, time.Minute)
	if got := check(true, time.Minute); got.LastRun.ID != first.LastRun.ID {
		t.Fatal("cooldown ignored")
	}
	check(false, 3*time.Minute)
	next := check(true, time.Minute)
	if next.LastRun.ID == first.LastRun.ID {
		t.Fatal("new edge did not fire after cooldown")
	}
	// A long offline gap does not replay checks. The edge restarts false, so a
	// still-true condition on return fires once (subject to the same cooldown).
	returned := check(true, time.Hour)
	if returned.LastRun.ID == next.LastRun.ID {
		t.Fatal("offline edge did not reset")
	}
	if got := check(true, time.Minute); got.LastRun.ID != returned.LastRun.ID {
		t.Fatal("offline gap replayed")
	}
	// These are ordinary self tasks, never synthetic watch completion events.
	batch, err := worker.Pull(c, 20, 0)
	if err != nil || len(batch) != 3 {
		t.Fatalf("deliveries: %+v %v", batch, err)
	}
	for _, m := range batch {
		if m.Type != "task" || m.From != "command-watcher" || m.To != "command-watcher" || !strings.Contains(m.Body, "condition matched") || strings.Contains(m.Body, "do-not-store") {
			t.Fatalf("wake identity/output: %+v", m)
		}
	}
	if _, err = worker.ChangeWake(c, id, "pause", false); err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ClaimWatch(c, wid, "runner-1"); err == nil {
		t.Fatal("paused condition claimed")
	}
	if _, err = worker.ChangeWake(c, id, "resume", false); err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ClaimWatch(c, wid, "another-runner"); err == nil {
		t.Fatal("wrong runner claimed")
	}
	// Running a conditional wake asks for one immediate check; it never delivers
	// the note before the runner reports a matching result.
	before, _ := worker.Wake(c, id)
	run, err := worker.ChangeWake(c, id, "run", false)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := worker.Wake(c, id)
	if run.Run != nil || after.LastRun.ID != before.LastRun.ID {
		t.Fatal("manual check sent without a command result")
	}
}

func TestWakeConditionRequiresFullRunnerAndEachMatch(t *testing.T) {
	c := ctx(t)
	clock := &cloudQuotaClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), clock)
	worker, _ := commandWatcher(t, h, t.TempDir())
	zero := 0
	in := api.WakeInput{Note: "Check result", Command: "echo ready", EverySec: 60, CooldownSec: &zero, EachMatch: true, Busy: "queue"}
	for _, access := range []string{"workspace", "readonly"} {
		if err := worker.ReportRuntime(c, api.Runtime{CLI: "codex", Access: access, MaxAccess: "full", Features: []string{"command_watch"}, RunnerInstance: "runner-1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := worker.AddWake(c, "", in, false); err == nil {
			t.Fatalf("%s condition allowed", access)
		}
	}
	commandRuntime(t, worker, "runner-1")
	bad := in
	bad.EverySec = 59
	if _, err := worker.AddWake(c, "", bad, false); err == nil {
		t.Fatal("short interval allowed")
	}
	bad = in
	bad.Match = "["
	if _, err := worker.AddWake(c, "", bad, false); err == nil {
		t.Fatal("bad regexp allowed")
	}
	added, err := worker.AddWake(c, "", in, false)
	if err != nil {
		t.Fatal(err)
	}
	watches, _ := worker.Watches(c, "command-watcher", "", false)
	wid := watches[0].ID
	last := ""
	for range 3 {
		claim, err := worker.ClaimWatch(c, wid, "runner-1")
		if err != nil {
			t.Fatal(err)
		}
		_, err = worker.CheckWatch(c, wid, api.WatchCheckRequest{Runner: "runner-1", CheckID: claim.ClaimID, ExitCode: 0, Result: "ready"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := worker.Wake(c, added.Wake.ID)
		if got.LastRun == nil || got.LastRun.ID == last {
			t.Fatal("each mode lost a match")
		}
		last = got.LastRun.ID
		clock.at.Add(int64(time.Minute))
	}
	clock.at.Add(int64(8 * 24 * time.Hour))
	if err = h.h.Watches.Tick(c); err != nil {
		t.Fatal(err)
	}
	got, err := worker.Wake(c, added.Wake.ID)
	if err != nil || got.Enabled || got.DisabledReason != "paused: runner gone" {
		t.Fatalf("offline pause: %+v %v", got, err)
	}
	if _, err = worker.ClaimWatch(c, wid, "runner-1"); err == nil {
		t.Fatal("offline pause did not fence checks")
	}
}

func TestWakeConditionSkippedCapDoesNotSpendCooldown(t *testing.T) {
	c := ctx(t)
	clock := &cloudQuotaClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	path := filepath.Join(t.TempDir(), "hub.db")
	h := startHubWithClock(t, path, app.DefaultMessagePolicy(), clock)
	worker, _ := commandWatcher(t, h, t.TempDir())
	in := api.WakeInput{Note: "Inspect", Command: "echo ready", EverySec: 60, EachMatch: true, Busy: "queue"}
	added, err := worker.AddWake(c, "", in, false)
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := worker.Watches(c, "command-watcher", "", false)
	wid := ws[0].ID
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent, err := sqlite.NewAgentRepo(db).Get(c, "command-watcher")
	if err != nil {
		t.Fatal(err)
	}
	setCount := func(n int) {
		t.Helper()
		v, _ := json.Marshal(map[string]any{"day": clock.Now().Format("2006-01-02"), "count": n})
		if err := sqlite.NewSettingRepo(db).Set(c, "wake-daily:"+agent.ID, string(v)); err != nil {
			t.Fatal(err)
		}
	}
	check := func() *api.Wake {
		t.Helper()
		w, err := worker.ClaimWatch(c, wid, "runner-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = worker.CheckWatch(c, wid, api.WatchCheckRequest{Runner: "runner-1", CheckID: w.ClaimID, ExitCode: 0}); err != nil {
			t.Fatal(err)
		}
		out, err := worker.Wake(c, added.Wake.ID)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	setCount(48)
	if out := check(); out.LastRun == nil || out.LastRun.Error != "skipped: daily limit" {
		t.Fatalf("cap: %+v", out)
	}
	setCount(0)
	clock.at.Add(int64(time.Minute))
	if out := check(); out.LastRun == nil || out.LastRun.Outcome != "sent" {
		t.Fatalf("skipped delivery spent cooldown: %+v", out)
	}
	before, _ := worker.Wake(c, added.Wake.ID)
	clock.at.Add(int64(time.Minute))
	if out := check(); out.LastRun.ID != before.LastRun.ID {
		t.Fatal("successful delivery did not spend cooldown")
	}
	if _, err = worker.ChangeWake(c, added.Wake.ID, "remove", false); err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ClaimWatch(c, wid, "runner-1"); err == nil {
		t.Fatal("removed condition claimed")
	}
}

func TestWakeConditionPolicyPauseAndOfflineNotice(t *testing.T) {
	c := ctx(t)
	clock := &cloudQuotaClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	path := filepath.Join(t.TempDir(), "hub.db")
	h := startHubWithClock(t, path, app.DefaultMessagePolicy(), clock)
	admin := h.admin()
	token, err := admin.CreateConsoleToken(c, "wake-owner")
	if err != nil {
		t.Fatal(err)
	}
	owner := h.client(token.Token)
	who, err := owner.Whoami(c)
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := commandWatcher(t, h, t.TempDir())
	if _, err = admin.SetAgentOwner(c, "command-watcher", who.Member.Name); err != nil {
		t.Fatal(err)
	}
	added, err := worker.AddWake(c, "", api.WakeInput{Note: "Inspect", Command: "echo ready", EverySec: 60}, false)
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := worker.Watches(c, "command-watcher", "", false)
	wid := ws[0].ID
	off := "off"
	if _, err = owner.WakePolicy(c, "command-watcher", &off, false); err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ClaimWatch(c, wid, "runner-1"); err == nil {
		t.Fatal("off policy still checks")
	}
	allow := "allow"
	if _, err = owner.WakePolicy(c, "command-watcher", &allow, false); err != nil {
		t.Fatal(err)
	}
	claimed, err := worker.ClaimWatch(c, wid, "runner-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.CheckWatch(c, wid, api.WatchCheckRequest{Runner: "runner-1", CheckID: claimed.ClaimID, ExitCode: 1}); err != nil {
		t.Fatal(err)
	}
	clock.at.Add(int64(8 * 24 * time.Hour))
	for range 2 {
		if err = h.h.Watches.Tick(c); err != nil {
			t.Fatal(err)
		}
	}
	out, err := worker.Wake(c, added.Wake.ID)
	if err != nil || out.Enabled || out.DisabledReason != "paused: runner gone" {
		t.Fatalf("offline: %+v %v", out, err)
	}
	h.stop()
	h2 := startHubWithClock(t, path, app.DefaultMessagePolicy(), clock)
	feed, err := h2.client(token.Token).Notices(c, 0, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, n := range feed.Notices {
		if strings.HasPrefix(n.Key, "wake-offline:") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("offline notices after restart: %d", count)
	}
}
