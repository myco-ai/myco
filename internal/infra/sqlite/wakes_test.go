package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestWakeMigrationPreservesLegacyAutomations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	r := NewAutomationRepo(db)
	a := &domain.Automation{ID: "aut_legacy", Name: "Legacy", To: "worker", Owner: "owner", From: "@console:owner", Body: "Check", Cron: "0 * * * *", Enabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if e = r.Create(ctx, a); e != nil {
		t.Fatal(e)
	}
	for _, col := range []string{"kind", "skipped_count", "last_skip_reason"} {
		if _, e = db.Exec(`ALTER TABLE automations DROP COLUMN ` + col); e != nil {
			t.Fatal(e)
		}
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	r = NewAutomationRepo(db)
	old, e := r.Get(ctx, a.ID)
	if e != nil || old.Kind != "" || old.From != a.From || old.Body != a.Body || old.SkippedCount != 0 || old.LastSkipReason != "" {
		t.Fatalf("legacy row: %+v %v", old, e)
	}
	wake := *a
	wake.ID = "wak_new"
	wake.Kind = "wake"
	wake.From = "worker"
	wake.SkippedCount = 2
	wake.LastSkipReason = "quota"
	if e = r.Create(ctx, &wake); e != nil {
		t.Fatal(e)
	}
	if n, e := r.Count(ctx); e != nil || n != 1 {
		t.Fatalf("wakes must not consume ordinary automation limits: %d %v", n, e)
	}
	created, e := r.Get(ctx, wake.ID)
	if e != nil || created.SkippedCount != 2 || created.LastSkipReason != "quota" {
		t.Fatalf("created deferral: %+v %v", created, e)
	}
	wake.Name = "Changed"
	wake.SkippedCount = 3
	wake.LastSkipReason = "busy"
	if e = r.Save(ctx, &wake); e != nil {
		t.Fatal(e)
	}
	got, e := r.Get(ctx, wake.ID)
	if e != nil || got.Kind != "wake" || got.Name != "Changed" || got.SkippedCount != 3 || got.LastSkipReason != "busy" {
		t.Fatalf("wake round trip: %+v %v", got, e)
	}
}
