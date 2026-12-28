package api

import "github.com/myco-ai/myco/internal/domain"

// Track is one thing an agent is pushing forward (/v1/tracks); hubs before
// tracks answer 404.
type (
	Track         = domain.Track
	TrackStep     = domain.TrackStep
	TrackReturned = domain.TrackReturned
)

// TrackList is GET /v1/tracks?agent=&project=&state=active|recent|all.
type TrackList struct {
	Tracks []*Track `json:"tracks"`
}

// TrackStepInput is a new step. Who: an agent, a person's sender
// ("@console:ann": the step then needs their OK), "owner", or "" for the
// track's agent itself. Together: at the same time as the step before it
// (hubs before parallel steps refuse the field).
type TrackStepInput struct {
	Title string `json:"title"`
	Who   string `json:"who,omitempty"`
	Note  string `json:"note,omitempty"`
	Link  string `json:"link,omitempty"`

	Together bool `json:"together,omitempty"`
}

// TrackCreate is POST /v1/tracks (agents only).
type TrackCreate struct {
	Title   string           `json:"title"`
	Project string           `json:"project,omitempty"`
	Steps   []TrackStepInput `json:"steps"`
}

// TrackUpdate is PATCH /v1/tracks/{id} (its agent only). Action: done,
// skip, back, note, ask, set, add or close. Step is a number (1 is the
// first) or an id, "" the one in hand (refused when several are); for add,
// the step to add after.
type TrackUpdate struct {
	Action    string           `json:"action"`
	Step      string           `json:"step,omitempty"`
	Title     *string          `json:"title,omitempty"`
	StepTitle *string          `json:"step_title,omitempty"`
	Who       *string          `json:"who,omitempty"`
	Together  *bool            `json:"together,omitempty"`
	Note      *string          `json:"note,omitempty"`
	Link      *string          `json:"link,omitempty"`
	NextNote  string           `json:"next_note,omitempty"`
	NextLink  string           `json:"next_link,omitempty"`
	Steps     []TrackStepInput `json:"steps,omitempty"`
	Dropped   bool             `json:"dropped,omitempty"`
}

// TrackDecide is POST /v1/tracks/{id}/decide: a person's answer to the step
// that waits for them. Step is its id and Round its round, as shown: an
// answer to an earlier version is refused (409). Note says what to change
// (required without approve); Body is what the agent is told, in the
// person's language.
type TrackDecide struct {
	Step    string `json:"step"`
	Round   int    `json:"round,omitempty"`
	Approve bool   `json:"approve"`
	Note    string `json:"note,omitempty"`
	Body    string `json:"body,omitempty"`
}

// TrackDrop is POST /v1/tracks/{id}/drop: a person ends it.
type TrackDrop struct {
	Body string `json:"body,omitempty"`
}
