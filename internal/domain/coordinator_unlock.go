package domain

import (
	"context"
	"time"
)

// CoordinatorUnlock lifts the coordinator tool limits for one coordinator
// of one project for a while: a project's owner lets it change the code
// itself in an emergency. Each one is kept, so statistics count them.
type CoordinatorUnlock struct {
	ID      string
	Project string // project name
	Agent   AgentName
	By      string // who unlocked it (a person's name)
	Reason  string
	// CreatedAt is when it was granted; ExpiresAt when it lapses by itself;
	// EndedAt, when set, is when it was locked again before that.
	CreatedAt time.Time
	ExpiresAt time.Time
	EndedAt   time.Time
}

// MaxCoordinatorUnlock bounds one unlock: limits come back by themselves.
const MaxCoordinatorUnlock = 24 * time.Hour

// Until is when the unlock stops (expired or locked again).
func (u *CoordinatorUnlock) Until() time.Time {
	if !u.EndedAt.IsZero() && u.EndedAt.Before(u.ExpiresAt) {
		return u.EndedAt
	}
	return u.ExpiresAt
}

// ActiveAt reports whether the limits are lifted at t.
func (u *CoordinatorUnlock) ActiveAt(t time.Time) bool {
	return !t.Before(u.CreatedAt) && t.Before(u.Until())
}

// CoordinatorUnlockFilter selects unlocks; empty fields match all. Since
// keeps those still in force at or after it.
type CoordinatorUnlockFilter struct {
	Project string
	Agent   AgentName
	Since   time.Time
}

// CoordinatorUnlockRepository keeps coordinator unlocks.
type CoordinatorUnlockRepository interface {
	Create(context.Context, *CoordinatorUnlock) error
	// End locks again every unlock of agent in project still in force at
	// t; it returns how many it ended.
	End(ctx context.Context, project string, agent AgentName, t time.Time) (int, error)
	List(context.Context, CoordinatorUnlockFilter) ([]*CoordinatorUnlock, error)
}
