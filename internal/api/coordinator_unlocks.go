package api

import "time"

// CoordinatorUnlock: a project's owner let one of its coordinators change
// the code itself until Until (hubs from v0.25.26).
type CoordinatorUnlock struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Agent     string    `json:"agent"`
	By        string    `json:"by"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// EndedAt is set when it was locked again before ExpiresAt.
	EndedAt *time.Time `json:"ended_at,omitempty"`
	// Until is when the limits came or come back; Active whether they are
	// lifted now.
	Until  time.Time `json:"until"`
	Active bool      `json:"active"`
}

// CoordinatorUnlockRequest is POST /v1/projects/{name}/coordinator/unlock.
type CoordinatorUnlockRequest struct {
	Agent string `json:"agent"`
	// Seconds is how long it lasts (60 to 86400).
	Seconds int    `json:"seconds"`
	Reason  string `json:"reason,omitempty"`
}

// CoordinatorLockRequest is POST /v1/projects/{name}/coordinator/lock.
type CoordinatorLockRequest struct {
	Agent string `json:"agent"`
}

// CoordinatorLockResult says whether an unlock was in force and ended.
type CoordinatorLockResult struct {
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Ended   bool   `json:"ended"`
}

// CoordinatorUnlockList is GET /v1/projects/{name}/coordinator/unlocks.
type CoordinatorUnlockList struct {
	Project string              `json:"project"`
	Unlocks []CoordinatorUnlock `json:"unlocks"`
}

// CoordinatorGuard is GET /v1/coordinator/guard: the projects the calling
// agent coordinates, and whether its limits are lifted in each.
type CoordinatorGuard struct {
	Agent    string                    `json:"agent"`
	Projects []CoordinatorGuardProject `json:"projects"`
}

type CoordinatorGuardProject struct {
	Project string `json:"project"`
	// UnlockedUntil is set while an unlock is in force.
	UnlockedUntil *time.Time `json:"unlocked_until,omitempty"`
}

// Coordinates reports whether the agent coordinates project ("" = any).
func (g *CoordinatorGuard) Coordinates(project string) bool {
	for _, p := range g.Projects {
		if project == "" || p.Project == project {
			return true
		}
	}
	return false
}

// Unlocked reports whether the limits are lifted at now in project ("" =
// in any project it coordinates).
func (g *CoordinatorGuard) Unlocked(project string, now time.Time) bool {
	for _, p := range g.Projects {
		if (project == "" || p.Project == project) && p.UnlockedUntil != nil && now.Before(*p.UnlockedUntil) {
			return true
		}
	}
	return false
}
