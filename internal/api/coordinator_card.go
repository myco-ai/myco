package api

import "time"

// CoordinatorCards is GET /v1/coordinator/card (from v0.25.26): the state
// card of each project the calling agent coordinates (the one asked with
// ?project=, else all of them). Runners and `myco inbox wait` put Text in
// front of every wake of a coordinator; `myco coordinator card` prints it.
// Hubs before v0.25.26 answer not found (the client says unsupported).
type CoordinatorCards struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Coordinates are all the projects the caller coordinates, also when
	// only one card was asked for; empty for an agent that coordinates
	// none (runners then ask again only after a while).
	Coordinates []string          `json:"coordinates"`
	Cards       []CoordinatorCard `json:"cards"`
}

// CoordinatorCard is what a project coordinator needs at every wake,
// read from the Hub's task board (the one source of truth) rather than
// from what it remembers. Task bodies are never included.
type CoordinatorCard struct {
	Project     string    `json:"project"`
	GeneratedAt time.Time `json:"generated_at"`
	// Goal is the project's goal (myco project edit --goal).
	Goal string `json:"goal,omitempty"`
	// Open are unfinished tasks the coordinator sent in the project,
	// overdue and stale first, at most CardMaxOpen; OpenTotal counts all.
	Open      []CardTask `json:"open"`
	OpenTotal int        `json:"open_total"`
	Overdue   int        `json:"overdue"`
	Stale     int        `json:"stale"`
	// Decisions are questions waiting for an answer: from a member to the
	// coordinator, or from the coordinator to whoever gave it the task.
	Decisions []CardDecision `json:"decisions"`
	// Free are members that work for the project (not external), online,
	// with nothing queued or at work and quota not used up; Busy have
	// tasks queued or at work; Unavailable counts the offline, away and
	// out-of-quota ones. People, shell and machine nodes are left out.
	Free        []CardMember `json:"free"`
	Busy        []CardMember `json:"busy"`
	Unavailable int          `json:"unavailable"`
	// Done are its tasks in the project that finished in the last 24
	// hours, newest first, at most CardMaxDone; DoneTotal counts all.
	Done      []CardTask `json:"done"`
	DoneTotal int        `json:"done_total"`
	// HeartbeatEverySec is the project's coordinator heartbeat interval;
	// 0 when it is off.
	HeartbeatEverySec int `json:"heartbeat_every_sec"`
	// Text is the card as a coordinator reads it (a few thousand
	// characters at most).
	Text string `json:"text"`
}

// Limits of a card's lists.
const (
	CardMaxOpen      = 10
	CardMaxDecisions = 5
	CardMaxMembers   = 6
	CardMaxDone      = 5
)

// CardTask is one task on a card.
type CardTask struct {
	ID     string    `json:"id"`
	To     string    `json:"to"`
	Status string    `json:"status"`
	SentAt time.Time `json:"sent_at"`
	// AgeSec is how long ago it was sent.
	AgeSec int64 `json:"age_sec"`
	// ExpectAt is when it was expected finished (message send --expect).
	ExpectAt *time.Time `json:"expect_at,omitempty"`
	Overdue  bool       `json:"overdue,omitempty"`
	Stale    bool       `json:"stale,omitempty"`
	// ClosedAt is when a finished task closed (Done only).
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

// CardDecision is a held task whose question waits for an answer.
type CardDecision struct {
	TaskID string `json:"task_id"`
	// From and To are the task's sender and recipient; WaitingOn is who
	// must answer (the task's sender).
	From      string    `json:"from"`
	To        string    `json:"to"`
	WaitingOn string    `json:"waiting_on"`
	Since     time.Time `json:"since"`
	WaitSec   int64     `json:"wait_sec"`
}

// CardMember is a member on a card.
type CardMember struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Queued     int    `json:"queued"`
	InProgress int    `json:"in_progress"`
	// Quota: available, blocked or unknown; Remaining the share left of
	// its tightest window when known.
	Quota     string   `json:"quota"`
	Remaining *float64 `json:"remaining,omitempty"`
}

// CoordinatorHeartbeat is GET/PUT /v1/projects/{name}/coordinator-heartbeat
// (from v0.25.26): how often the Hub wakes the project's coordinators
// while they have unfinished tasks or decisions waiting.
type CoordinatorHeartbeat struct {
	Project string `json:"project"`
	// EverySec is the interval; 0 when heartbeats are off. Default is
	// true when the project never set one (45 minutes).
	EverySec int  `json:"every_sec"`
	Default  bool `json:"default,omitempty"`
}

// CoordinatorHeartbeatRequest sets the interval: 600 to 86400 seconds,
// or 0 to turn heartbeats off.
type CoordinatorHeartbeatRequest struct {
	EverySec int `json:"every_sec"`
}
