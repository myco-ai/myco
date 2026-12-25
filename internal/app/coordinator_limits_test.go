package app

import (
	"context"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Person threads the coordinator finished alone count against those in
// which it handed work out.
func TestCoordinatorSelfVersusDelegated(t *testing.T) {
	now := time.Unix(1800000000, 0)
	f := domain.CoordinationFilter{Since: now.Add(-time.Hour), Until: now}
	tasks := timingFixture{
		// Done alone.
		{ID: "a", Thread: "a", From: "@console:demo", To: "coord", Created: now.Add(-50 * time.Minute), Replied: now, Done: true},
		{ID: "b", Thread: "b", From: "@console:demo", To: "coord", Created: now.Add(-40 * time.Minute), Replied: now, Done: true},
		// Delegated in its thread.
		{ID: "c", Thread: "c", From: "@console:demo", To: "coord", Created: now.Add(-30 * time.Minute), Replied: now, Done: true},
		{ID: "c1", Thread: "c", From: "coord", To: "worker", Created: now.Add(-29 * time.Minute)},
		// Neither: still open, nothing delegated.
		{ID: "d", Thread: "d", From: "@console:demo", To: "coord", Created: now.Add(-20 * time.Minute)},
		// A task to itself is not delegation.
		{ID: "e", Thread: "e", From: "@console:demo", To: "coord", Created: now.Add(-10 * time.Minute), Done: true},
		{ID: "e1", Thread: "e", From: "coord", To: "coord", Created: now.Add(-9 * time.Minute)},
	}
	out, err := NewCoordinationService(tasks).Coordinator(context.Background(), f, "coord")
	if err != nil {
		t.Fatal(err)
	}
	if out.SelfCompleted != 3 || out.DelegatedThreads != 1 || out.SelfShare == nil || *out.SelfShare != .75 {
		t.Fatalf("self %d, delegated %d, share %v", out.SelfCompleted, out.DelegatedThreads, out.SelfShare)
	}
	empty, _ := NewCoordinationService(timingFixture{}).Coordinator(context.Background(), f, "coord")
	if empty.SelfShare != nil {
		t.Fatal("share without threads")
	}
}

type unlockFixture []*domain.CoordinatorUnlock

func (f unlockFixture) Create(context.Context, *domain.CoordinatorUnlock) error { return nil }
func (f unlockFixture) End(context.Context, string, domain.AgentName, time.Time) (int, error) {
	return 0, nil
}
func (f unlockFixture) List(_ context.Context, q domain.CoordinatorUnlockFilter) ([]*domain.CoordinatorUnlock, error) {
	var out []*domain.CoordinatorUnlock
	for _, u := range f {
		if (q.Agent == "" || u.Agent == q.Agent) && (q.Since.IsZero() || !u.Until().Before(q.Since)) {
			out = append(out, u)
		}
	}
	return out, nil
}

// Unlocks count where they overlap the window, for as long as they do.
func TestCoordinatorUnlockWindow(t *testing.T) {
	now := time.Unix(1800000000, 0)
	h := time.Hour
	s := &CoordinatorUnlockService{repo: unlockFixture{
		{Agent: "coord", CreatedAt: now.Add(-30 * h), ExpiresAt: now.Add(-29 * h)},                                // before the window
		{Agent: "coord", CreatedAt: now.Add(-25 * h), ExpiresAt: now.Add(-23 * h)},                                // half in: 1h
		{Agent: "coord", CreatedAt: now.Add(-2 * h), ExpiresAt: now.Add(-h), EndedAt: now.Add(-90 * time.Minute)}, // locked early: 30m
		{Agent: "other", CreatedAt: now.Add(-2 * h), ExpiresAt: now.Add(-h)},
	}}
	n, d, err := s.Window(context.Background(), "coord", now.Add(-24*h), now)
	if err != nil || n != 2 || d != 90*time.Minute {
		t.Fatalf("%d unlocks, %v, %v", n, d, err)
	}
	u := domain.CoordinatorUnlock{CreatedAt: now, ExpiresAt: now.Add(h), EndedAt: now.Add(10 * time.Minute)}
	if !u.ActiveAt(now.Add(5*time.Minute)) || u.ActiveAt(now.Add(20*time.Minute)) || u.ActiveAt(now.Add(-time.Second)) {
		t.Fatal("ActiveAt")
	}
}
