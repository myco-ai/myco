package sqlite_test

import (
	"context"
	"errors"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func TestGoalMigrationAtomicWakeAndRollback(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	db, e := sqlite.Open(path)
	mustNoErr(t, e)
	old := newMsg(t, "old", "sender", "worker", domain.TypeTask, t0)
	mustNoErr(t, sqlite.NewMessageRepo(db).Create(ctx, old))
	_, e = db.Exec(`DROP TABLE goals`)
	mustNoErr(t, e)
	mustNoErr(t, db.Close())
	db, e = sqlite.Open(path)
	mustNoErr(t, e)
	defer db.Close()
	_, e = sqlite.NewMessageRepo(db).Get(ctx, "old")
	mustNoErr(t, e)
	repo := sqlite.NewGoalRepo(db)
	g := &domain.GoalRecord{Goal: domain.Goal{ID: "gol_demo", Agent: "worker", State: "active"}, Rounds: []domain.GoalRound{}}
	mustNoErr(t, repo.Create(ctx, g))
	_, _, e = repo.Mutate(ctx, g.Goal.ID, func(r *domain.GoalRecord, _ *domain.Message, _ domain.GoalWork) ([]*domain.Message, error) {
		r.Goal.Round++
		return nil, errors.New("abort")
	})
	if e == nil {
		t.Fatal("rollback error disappeared")
	}
	got, e := repo.Get(ctx, g.Goal.ID)
	mustNoErr(t, e)
	if got.Goal.Round != 0 {
		t.Fatal("mutation survived rollback")
	}
	// Insertion failure must roll back the round as well.
	_, _, e = repo.Mutate(ctx, g.Goal.ID, func(r *domain.GoalRecord, _ *domain.Message, _ domain.GoalWork) ([]*domain.Message, error) {
		r.Goal.Round++
		return []*domain.Message{old}, nil
	})
	if e == nil {
		t.Fatal("duplicate message accepted")
	}
	got, e = repo.Get(ctx, g.Goal.ID)
	mustNoErr(t, e)
	if got.Goal.Round != 0 {
		t.Fatal("round committed without wake")
	}
}

func TestGoalWaitingLegacyJSONAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlite.Open(path)
	mustNoErr(t, err)
	// A real pre-diagnostic record, not marshalled from the new struct.
	_, err = db.Exec(`INSERT INTO goals(id,agent,state,data) VALUES('gol_legacy','worker','active',?)`, `{"goal":{"id":"gol_legacy","agent":"worker","state":"active"},"rounds":[],"creator_id":"creator"}`)
	mustNoErr(t, err)
	mustNoErr(t, db.Close())
	db, err = sqlite.Open(path)
	mustNoErr(t, err)
	repo := sqlite.NewGoalRepo(db)
	g, err := repo.Get(ctx, "gol_legacy")
	mustNoErr(t, err)
	if g.Goal.WaitingReason != "" || g.Goal.WaitingSince != nil || g.WaitingNotifiedAt != nil {
		t.Fatal(g)
	}
	now := time.Unix(1800000000, 0).UTC()
	_, _, err = repo.Mutate(ctx, "gol_legacy", func(r *domain.GoalRecord, _ *domain.Message, work domain.GoalWork) ([]*domain.Message, error) {
		if work.OpenTasks != 0 || work.QueuedTasks != 0 {
			t.Fatal(work)
		}
		r.Goal.WaitingReason = "agent busy: 1 open tasks"
		r.Goal.WaitingSince = &now
		r.WaitingNotifiedAt = &now
		return nil, nil
	})
	mustNoErr(t, err)
	mustNoErr(t, db.Close())
	db, err = sqlite.Open(path)
	mustNoErr(t, err)
	defer db.Close()
	g, err = sqlite.NewGoalRepo(db).Get(ctx, "gol_legacy")
	mustNoErr(t, err)
	if g.Goal.WaitingSince == nil || !g.Goal.WaitingSince.Equal(now) || g.WaitingNotifiedAt == nil || g.CreatorID != "creator" {
		t.Fatal(g)
	}
}
