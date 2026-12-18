package domain

import (
	"context"
	"time"
)

// Call contains routing metadata only; it never grants task or tool authority.
// NeedsApproval remains for older clients; enabled App calls no longer require individual approval.
type Call struct {
	ID              string    `json:"id"`
	Owner           string    `json:"-"`
	Agent           string    `json:"agent"`
	AgentID         string    `json:"-"`
	TaskID          string    `json:"task_id"`
	QuestionID      string    `json:"question_id,omitempty"`
	Event           string    `json:"event"`
	Reason          string    `json:"reason"`
	Channel         string    `json:"channel"`
	Urgency         string    `json:"urgency"`
	State           string    `json:"state"`
	Detail          string    `json:"detail,omitempty"`
	QuietUntil      time.Time `json:"quiet_until,omitzero"`
	QuietZone       string    `json:"quiet_zone,omitempty"`
	NeedsApproval   bool      `json:"needs_approval"`
	Device          string    `json:"-"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	RangAt          time.Time `json:"rang_at,omitempty"`
	ConnectedAt     time.Time `json:"connected_at,omitempty"`
	LeaseUntil      time.Time `json:"-"`
	HumanApproved   bool      `json:"-"`
	InitialTerminal bool      `json:"-"`
	OutcomePending  bool      `json:"-"`
}

func (c Call) Active() bool {
	return c.State == "requested" || c.State == "ringing" || c.State == "connected"
}

// CallGrant is made by the human, never by an agent. AgentID prevents name reuse.
type CallGrant struct {
	Channel     string `json:"channel"`
	AgentID     string `json:"agent_id"`
	Agent       string `json:"agent"`
	Event       string `json:"event"`
	Urgent      bool   `json:"urgent"`
	BypassQuiet bool   `json:"bypass_quiet"`
}

// CallQuietEditor can change only quiet hours; immutable AgentID prevents name reuse.
type CallQuietEditor struct {
	AgentID string `json:"agent_id"`
	Agent   string `json:"agent"`
}

type CallPolicy struct {
	// Omit nil for older Hubs, but retain [] as an explicit owner revocation.
	QuietEditors []CallQuietEditor `json:"quiet_editors,omitzero"`
	Version      int64             `json:"version"`
	Enabled      bool              `json:"enabled"`
	DailyLimit   int               `json:"daily_limit,omitempty"`
	// UsedToday is how many calls have rung today in Zone: filled in when the
	// policy is read, never taken from a client.
	UsedToday int         `json:"used_today,omitempty"`
	Zone      string      `json:"zone"`
	QuietFrom int         `json:"quiet_from"`
	QuietTo   int         `json:"quiet_to"`
	Grants    []CallGrant `json:"grants"`
}

// EffectiveDailyLimit preserves the three-call default for older stored policies.
func (p CallPolicy) EffectiveDailyLimit() int {
	if p.DailyLimit == 0 {
		return 3
	}
	return p.DailyLimit
}

func DefaultCallPolicy() CallPolicy {
	return CallPolicy{Zone: "", QuietFrom: 22 * 60, QuietTo: 8 * 60, Grants: []CallGrant{}}
}

type CallDevice struct {
	ID    string
	Until time.Time
}

// CallStore is updated with compare-and-swap: quota, deduplication, policy and
// claims change atomically, including across Hub processes sharing SQLite.
type CallStore struct {
	Generation int64        `json:"generation"`
	Policy     CallPolicy   `json:"policy"`
	Calls      []Call       `json:"calls"`
	Devices    []CallDevice `json:"devices"`
}
type CallRepository interface {
	Get(context.Context, string) (*CallStore, error)
	Save(context.Context, string, *CallStore, int64) error
	Owners(context.Context) ([]string, error)
}
type CallChanged struct{ Call Call }

func (CallChanged) EventName() string { return "call.changed" }
