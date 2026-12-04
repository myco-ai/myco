package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWakeQuotaCapNoticeAndPersistence(t *testing.T) {
	c := ctx(t)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "hub.db")
	h := startHubWithClock(t, path, app.DefaultMessagePolicy(), projectAutomationClock{now})
	admin := h.admin()
	token, e := admin.CreateConsoleToken(c, "owner-app")
	if e != nil {
		t.Fatal(e)
	}
	owner := h.client(token.Token)
	who, e := owner.Whoami(c)
	if e != nil {
		t.Fatal(e)
	}
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}}))
	if _, e = admin.SetAgentOwner(c, "worker", who.Member.Name); e != nil {
		t.Fatal(e)
	}
	db, e := sqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	repo := sqlite.NewAgentRepo(db)
	a, e := repo.Get(c, "worker")
	if e != nil {
		t.Fatal(e)
	}
	a.Runtime.Quota = &domain.Quota{At: now, CheckedAt: now, Status: "blocked"}
	if e = repo.SetRuntime(c, a.Name, a.Runtime); e != nil {
		t.Fatal(e)
	}
	in := api.WakeInput{Note: "Check status", Cron: "*/30 * * * *", Busy: "queue"}
	added, e := worker.AddWake(c, "", in, false)
	if e != nil {
		t.Fatal(e)
	}
	result, e := worker.ChangeWake(c, added.Wake.ID, "run", false)
	if e != nil || result.Run.Error != "skipped: quota" {
		t.Fatalf("quota: %+v %v", result, e)
	}
	a.Runtime.Quota = nil
	if e = repo.SetRuntime(c, a.Name, a.Runtime); e != nil {
		t.Fatal(e)
	}
	// A persisted cap is shared across all wakes and survives Hub reconstruction.
	daily, _ := json.Marshal(map[string]any{"day": now.Format("2006-01-02"), "count": 48})
	if e = sqlite.NewSettingRepo(db).Set(c, "wake-daily:"+a.ID, string(daily)); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		result, e = worker.ChangeWake(c, added.Wake.ID, "run", false)
		if e != nil || result.Run.Error != "skipped: daily limit" {
			t.Fatalf("cap: %+v %v", result, e)
		}
	}
	h.stop()
	h2 := startHubWithClock(t, path, app.DefaultMessagePolicy(), projectAutomationClock{now})
	// Inspect the persisted notice through the original owner's credential on the reopened Hub.
	owner = h2.client(token.Token)
	feed, e := owner.Notices(c, 0, 100, 0)
	if e != nil {
		t.Fatal(e)
	}
	count := 0
	for _, n := range feed.Notices {
		if strings.HasPrefix(n.Key, "wake-cap:") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("daily cap should notify once: %d %+v", count, feed)
	}
	resumed := h2.admin()
	out, e := resumed.ChangeWake(c, added.Wake.ID, "run", false)
	if e != nil || out.Run.Error != "skipped: daily limit" {
		t.Fatalf("cap after restart: %+v %v", out, e)
	}
}
