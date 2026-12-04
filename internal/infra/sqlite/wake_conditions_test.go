package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestWakeConditionMigrationAndPausedCAS(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	aut := &domain.Automation{ID: "wak_existing", Kind: "wake", Name: "Old wake", To: "worker", From: "worker", Body: "Earlier note", Enabled: true, CreatedAt: now, UpdatedAt: now, Cron: "0 * * * *"}
	if err = NewAutomationRepo(db).Create(ctx, aut); err != nil {
		t.Fatal(err)
	}
	bounded := &domain.Watch{ID: "wat_old", Agent: "worker", State: domain.WatchWatching, Kind: "command", Command: "echo ok", Deadline: now.Add(time.Hour)}
	if err = NewWatchRepo(db).Create(ctx, bounded); err != nil {
		t.Fatal(err)
	}
	for table, cols := range map[string][]string{"automations": {"cond_cmd", "cond_match", "cond_every_sec", "cond_mode", "cooldown_sec", "last_fired_at"}, "watches": {"standing", "automation_id"}} {
		for _, col := range cols {
			if _, err = db.Exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", table, col)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := NewAutomationRepo(db).Get(ctx, aut.ID)
	if err != nil || got.Kind != "wake" || got.CondCmd != "" || !got.LastFiredAt.IsZero() {
		t.Fatalf("old wake: %+v %v", got, err)
	}
	repo := NewWatchRepo(db)
	old, err := repo.Get(ctx, bounded.ID)
	if err != nil || old.Standing {
		t.Fatalf("old bounded watch: %+v %v", old, err)
	}
	old.State = domain.WatchStopped
	changed, _, _, err := repo.Save(ctx, old, old.Deadline, 0, nil)
	if err != nil || !changed {
		t.Fatal("stop bounded", changed, err)
	}
	old.State = domain.WatchWatching
	changed, _, _, err = repo.Save(ctx, old, old.Deadline, 0, nil)
	if err != nil || changed {
		t.Fatal("terminal bounded watch reopened", changed, err)
	}
	standing := &domain.Watch{ID: "wat_standing", Agent: "worker", State: domain.WatchWatching, Kind: "command", Command: "echo ok", Deadline: now.Add(90 * 24 * time.Hour), Standing: true, AutomationID: aut.ID}
	if err = repo.Create(ctx, standing); err != nil {
		t.Fatal(err)
	}
	standing.State = "paused"
	changed, _, _, err = repo.Save(ctx, standing, standing.Deadline, 0, nil)
	if err != nil || !changed {
		t.Fatal("pause", changed, err)
	}
	stale := *standing
	standing.State = domain.WatchWatching
	changed, _, _, err = repo.Save(ctx, standing, standing.Deadline, 0, nil)
	if err != nil || !changed {
		t.Fatal("resume", changed, err)
	}
	stale.State = domain.WatchStopped
	changed, _, _, err = repo.Save(ctx, &stale, stale.Deadline, 0, nil)
	if err != nil || changed {
		t.Fatal("stale revision accepted", changed, err)
	}
	got.CondCmd = "echo ok"
	got.CondMatch = "ok"
	got.CondEverySec = 60
	got.CondMode = "each"
	got.CooldownSec = 0
	got.LastFiredAt = now
	if err = NewAutomationRepo(db).Save(ctx, got); err != nil {
		t.Fatal(err)
	}
	round, err := NewAutomationRepo(db).Get(ctx, got.ID)
	if err != nil || round.CondCmd != got.CondCmd || round.CondMode != "each" || !round.LastFiredAt.Equal(now) {
		t.Fatalf("condition round trip: %+v %v", round, err)
	}
}
