package api

import "time"

// Wake is a scheduled note for Agent, created by itself, its owner or a project coordinator.
type Wake struct {
	CreatedBy      string         `json:"created_by,omitempty"`
	SkippedCount   int            `json:"skipped_count,omitempty"`
	LastSkipReason string         `json:"last_skip_reason,omitempty"`
	ID             string         `json:"id"`
	Agent          string         `json:"agent"`
	Name           string         `json:"name"`
	Note           string         `json:"note"`
	Project        string         `json:"project,omitempty"`
	Cron           string         `json:"cron,omitempty"`
	TZ             string         `json:"tz,omitempty"`
	At             *time.Time     `json:"at,omitempty"`
	StartsAt       *time.Time     `json:"starts_at,omitempty"`
	EndsAt         *time.Time     `json:"ends_at,omitempty"`
	Enabled        bool           `json:"enabled"`
	Busy           string         `json:"busy"`
	DisabledReason string         `json:"disabled_reason,omitempty"`
	NextRunAt      *time.Time     `json:"next_run_at,omitempty"`
	LastRun        *AutomationRun `json:"last_run,omitempty"`
	Command        string         `json:"cmd,omitempty"`
	Match          string         `json:"match,omitempty"`
	EverySec       int            `json:"every_sec,omitempty"`
	Mode           string         `json:"cond_mode,omitempty"`
	CooldownSec    int            `json:"cooldown_sec"`
	LastCheck      *WatchCheck    `json:"last_check,omitempty"`
	WaitingReason  string         `json:"waiting_reason,omitempty"`
}

// WakeNote is GET /v1/wakes/{id}/note, restricted to the wake's agent.
type WakeNote struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
}

type WakeInput struct {
	Command     string `json:"cmd,omitempty"`
	Match       string `json:"match,omitempty"`
	EverySec    int    `json:"every_sec,omitempty"`
	CooldownSec *int   `json:"cooldown_sec,omitempty"`
	EachMatch   bool   `json:"each_match,omitempty"`

	InSec   int    `json:"in_sec,omitempty"`
	Name    string `json:"name,omitempty"`
	Note    string `json:"note"`
	Project string `json:"project,omitempty"`
	Cron    string `json:"cron,omitempty"`
	TZ      string `json:"tz,omitempty"`
	At      string `json:"at,omitempty"`
	Starts  string `json:"starts,omitempty"`
	Ends    string `json:"ends,omitempty"`
	Busy    string `json:"busy,omitempty"`
}
type WakeList struct {
	Wakes []Wake `json:"wakes"`
}
type WakeResult struct {
	Wake       *Wake          `json:"wake,omitempty"`
	Status     string         `json:"status"`
	ApprovalID string         `json:"approval_id,omitempty"`
	Run        *AutomationRun `json:"run,omitempty"`
}

// WakeRuns is what a wake did, newest first (GET /v1/wakes/{id}/runs,
// hubs after v0.24.19).
type WakeRuns struct {
	Runs []AutomationRun `json:"runs"`
}
type WakePatch struct {
	Enabled *bool `json:"enabled,omitempty"`
}
type WakePolicy struct {
	Policy string `json:"policy"`
}
