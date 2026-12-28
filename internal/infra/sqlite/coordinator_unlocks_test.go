package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestCoordinatorUnlockRepo(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewCoordinatorUnlockRepo(db)
	ctx := context.Background()
	now := time.UnixMilli(1800000000000).UTC()
	for i, u := range []*domain.CoordinatorUnlock{
		{ID: "old", Project: "demo", Agent: "coord", By: "alice", CreatedAt: now.Add(-48 * time.Hour), ExpiresAt: now.Add(-47 * time.Hour)},
		{ID: "now", Project: "demo", Agent: "coord", By: "alice", Reason: "hotfix", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "elsewhere", Project: "other", Agent: "coord", By: "bob", CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if err := r.Create(ctx, u); err != nil {
			t.Fatal(i, err)
		}
	}
	got, err := r.List(ctx, domain.CoordinatorUnlockFilter{Project: "demo", Agent: "coord", Since: now})
	if err != nil || len(got) != 1 || got[0].ID != "now" || got[0].Reason != "hotfix" || !got[0].ActiveAt(now) {
		t.Fatalf("%+v %v", got, err)
	}
	if n, err := r.End(ctx, "demo", "coord", now); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, _ := r.End(ctx, "demo", "coord", now.Add(time.Minute)); n != 0 {
		t.Fatal("ended twice")
	}
	got, _ = r.List(ctx, domain.CoordinatorUnlockFilter{Project: "demo", Agent: "coord", Since: now.Add(time.Second)})
	if len(got) != 0 {
		t.Fatalf("ended unlock still listed: %+v", got)
	}
	all, _ := r.List(ctx, domain.CoordinatorUnlockFilter{Agent: "coord"})
	if len(all) != 3 {
		t.Fatalf("all: %d", len(all))
	}
}
