package integration_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// A person who manages an agent can see what each of its wakes did and
// change one in place; the agent itself cannot edit (it adds a new one).
func TestWakeRunsAndEdit(t *testing.T) {
	c := ctx(t)
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), projectAutomationClock{now})
	admin := h.admin()
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "inbox", SessionID: "worker"}}))
	other := h.client(h.register(api.RegisterRequest{Name: "other", Binding: api.Binding{Harness: "inbox", SessionID: "other"}}))
	added, e := worker.AddWake(c, "", api.WakeInput{Name: "Follow up", Note: "Check the pending review", Cron: "*/30 * * * *", Busy: "skip"}, false)
	if e != nil {
		t.Fatal(e)
	}
	id := added.Wake.ID

	// Two runs: one sent, then one skipped while that task is still open.
	if r, e := worker.ChangeWake(c, id, "run", false); e != nil || r.Run.Outcome != "sent" {
		t.Fatalf("first run: %+v %v", r, e)
	}
	if r, e := worker.ChangeWake(c, id, "run", false); e != nil || r.Run.Outcome != "skipped" {
		t.Fatalf("second run: %+v %v", r, e)
	}
	runs, e := admin.WakeRuns(c, id, 0)
	if e != nil || len(runs.Runs) != 2 {
		t.Fatalf("runs: %+v %v", runs, e)
	}
	if runs.Runs[0].Outcome != "skipped" || runs.Runs[1].Outcome != "sent" || runs.Runs[1].MessageID == "" {
		t.Fatalf("runs newest first, the sent one names its task: %+v", runs.Runs)
	}
	if one, e := worker.WakeRuns(c, id, 1); e != nil || len(one.Runs) != 1 {
		t.Fatalf("limit: %+v %v", one, e)
	}
	if _, e := other.WakeRuns(c, id, 0); e == nil {
		t.Fatal("another agent saw this wake's runs")
	}

	// The agent cannot edit its own wake in place.
	edit := api.WakeInput{Name: "Review once", Note: "Look at the review again", At: now.Add(2 * time.Hour).Format(time.RFC3339), Busy: "queue"}
	if _, e := worker.EditWake(c, id, edit, false); e == nil {
		t.Fatal("an agent edited its wake in place")
	}
	// A dry run changes nothing.
	if _, e := admin.EditWake(c, id, edit, true); e != nil {
		t.Fatal(e)
	}
	if w, _ := admin.Wake(c, id); w.Name != "Follow up" || w.Cron == "" {
		t.Fatalf("dry run changed it: %+v", w)
	}
	got, e := admin.EditWake(c, id, edit, false)
	if e != nil {
		t.Fatal(e)
	}
	w := got.Wake
	if w.ID != id || w.Name != "Review once" || w.Note != "Look at the review again" || w.Cron != "" || w.At == nil || !w.At.Equal(now.Add(2*time.Hour)) ||
		w.NextRunAt == nil || !w.NextRunAt.Equal(now.Add(2*time.Hour)) || w.Busy != "queue" || !w.Enabled {
		t.Fatalf("edited: %+v", w)
	}
	if runs, _ := admin.WakeRuns(c, id, 0); len(runs.Runs) != 2 {
		t.Fatalf("an edit keeps the runs: %+v", runs)
	}
	// Invalid input is refused as on create.
	if _, e := admin.EditWake(c, id, api.WakeInput{Note: "x", Cron: "*/30 * * * *", At: now.Add(time.Hour).Format(time.RFC3339)}, false); e == nil {
		t.Fatal("two schedules accepted")
	}
	// A paused wake stays paused when edited.
	if _, e := admin.ChangeWake(c, id, "pause", false); e != nil {
		t.Fatal(e)
	}
	got, e = admin.EditWake(c, id, api.WakeInput{Name: "Daily", Note: "Daily look", Cron: "0 9 * * *"}, false)
	if e != nil || got.Wake.Enabled || got.Wake.NextRunAt != nil || got.Wake.Cron != "0 9 * * *" {
		t.Fatalf("paused edit: %+v %v", got, e)
	}
}
