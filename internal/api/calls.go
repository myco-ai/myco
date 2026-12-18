package api

import (
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Call may be refused at creation with failed/quiet_hours and quiet_until/quiet_zone.
type Call = domain.Call

// CallStatus describes delivery only; connecting never authorizes task actions.
type CallStatus struct {
	Call
	Outcome   string    `json:"outcome"`
	OutcomeAt time.Time `json:"outcome_at"`
	Summary   string    `json:"summary"`
}

// CallPolicy includes the owner's daily_limit (1–100). An omitted/zero limit
// preserves the current value on PUT; a previously unset policy defaults to 3.
type CallPolicy = domain.CallPolicy
type CallRequest struct {
	TaskID  string `json:"task_id"`
	Reason  string `json:"reason"`
	Channel string `json:"channel"`
	Urgency string `json:"urgency"`
}
type CallList struct {
	Calls []Call `json:"calls"`
}
type CallPresence struct {
	Available bool `json:"available"`
}
type CallAction struct {
	Action      string `json:"action"`
	Urgent      bool   `json:"urgent,omitempty"`
	BypassQuiet bool   `json:"bypass_quiet,omitempty"`
}

// CallQuietPolicy exposes only the delegated quiet-hours capability.
type CallQuietPolicy struct {
	Version   int64  `json:"version"`
	QuietFrom int    `json:"quiet_from"`
	QuietTo   int    `json:"quiet_to"`
	Zone      string `json:"zone"`
	CanEdit   bool   `json:"can_edit"`
}
type SetCallQuietHours struct {
	Version   int64 `json:"version"`
	QuietFrom int   `json:"quiet_from"`
	QuietTo   int   `json:"quiet_to"`
}
