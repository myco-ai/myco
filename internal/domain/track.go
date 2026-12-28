package domain

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A Track (推进中的事) is one thing an agent, usually a project's
// coordinator, is pushing forward: a few steps, each ticked when it is done,
// some of them waiting for somebody. It is a board the agent keeps for
// people to look at. Nothing runs by itself: that is a workflow. And it
// outlives the task that started it: a plan belongs to one task.
type Track struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Project string `json:"project,omitempty"`
	Title   string `json:"title"`
	State   string `json:"state"`
	// Steps in order. Whichever open one comes first is the one in hand
	// (StepDoing), with those that go on at the same time (Together); steps
	// may be added, skipped and gone back to on the way.
	Steps []TrackStep `json:"steps"`
	// WaitingFor is the person the first step in hand waits for
	// ("@console:ann"), "" when it is with an agent. Others in hand may wait
	// too: Waiting has them all.
	WaitingFor string     `json:"waiting_for,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// TrackStep is one step of a track.
type TrackStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	// Together: it goes on at the same time as the step before it. Such
	// steps are in hand at once, and what follows waits for all of them.
	Together bool `json:"together,omitempty"`
	// Who does it: an agent's name, or a person's sender ("@console:ann"),
	// whose OK it then needs. "" is the track's agent itself.
	Who string `json:"who,omitempty"`
	// Note is the latest word on it ("3 of 7 endpoints"); Link is what to
	// look at: a web address or a message's id.
	Note string `json:"note,omitempty"`
	Link string `json:"link,omitempty"`
	// Round counts how often a person was asked (a new version after they
	// wanted changes is a new round).
	Round    int            `json:"round,omitempty"`
	Returned *TrackReturned `json:"returned,omitempty"`
	// By ticked or skipped it; Approved when it was the person's own OK.
	By        string     `json:"by,omitempty"`
	Approved  bool       `json:"approved,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	DoneAt    *time.Time `json:"done_at,omitempty"`
}

// TrackReturned is a person wanting changes: the step is with the agent
// again until it asks once more.
type TrackReturned struct {
	By   string    `json:"by"`
	Note string    `json:"note"`
	At   time.Time `json:"at"`
}

// Track and step states.
const (
	TrackActive  = "active"
	TrackDone    = "done"
	TrackDropped = "dropped"

	TrackStepTodo    = "todo"
	TrackStepDoing   = "doing"
	TrackStepDone    = "done"
	TrackStepSkipped = "skipped"
)

// Limits.
const (
	MaxTrackTitle   = 80
	MaxTrackNote    = 500
	MaxTrackSteps   = 30
	MaxActiveTracks = 20
	// PersonPrefix starts a person's sender name.
	PersonPrefix = "@console:"
)

func (s *TrackStep) open() bool { return s.State == TrackStepTodo || s.State == TrackStepDoing }

// Person reports whether the step is a person's (it needs their OK).
func (s *TrackStep) Person() bool { return strings.HasPrefix(s.Who, PersonPrefix) }

// Group is where the steps that go on together with step i begin and end
// (steps[from:to]); a step on its own is a group of one.
func (t *Track) Group(i int) (from, to int) {
	for from = i; from > 0 && t.Steps[from].Together; from-- {
	}
	for to = i + 1; to < len(t.Steps) && t.Steps[to].Together; to++ {
	}
	return from, to
}

// openFrom is the open steps of the first group from step i on that has any.
func (t *Track) openFrom(i int) []*TrackStep {
	var out []*TrackStep
	for i < len(t.Steps) && len(out) == 0 {
		from, to := t.Group(i)
		for i = from; i < to; i++ {
			if t.Steps[i].open() {
				out = append(out, &t.Steps[i])
			}
		}
	}
	return out
}

// InHand is the steps in hand: one, or several that go on together; none
// when all are finished.
func (t *Track) InHand() []*TrackStep { return t.openFrom(0) }

// After is what follows step s: the open steps of the next group.
func (t *Track) After(s *TrackStep) []*TrackStep {
	for i := range t.Steps {
		if &t.Steps[i] == s {
			_, to := t.Group(i)
			return t.openFrom(to)
		}
	}
	return nil
}

// Waiting is the steps in hand that wait for a person's OK now.
func (t *Track) Waiting() []*TrackStep {
	if t.State != TrackActive {
		return nil
	}
	var out []*TrackStep
	for _, s := range t.InHand() {
		if s.State == TrackStepDoing && s.Person() && s.Returned == nil {
			out = append(out, s)
		}
	}
	return out
}

// AskRef names what a person is asked on step s: it changes with the step
// and with every new round.
func (t *Track) AskRef(s *TrackStep) string {
	return "track:" + t.ID + ":" + s.ID + ":" + strconv.Itoa(s.Round)
}

// AskRefs names all the track waits for people on now.
func (t *Track) AskRefs() []string {
	var out []string
	for _, s := range t.Waiting() {
		out = append(out, t.AskRef(s))
	}
	return out
}

// OneOf is the only one of steps, or an error that says to name one.
func (t *Track) OneOf(steps []*TrackStep) (*TrackStep, error) {
	if len(steps) == 1 {
		return steps[0], nil
	}
	if len(steps) == 0 {
		return nil, Errf(CodeInvalidState, "%s has no step left to do", t.ID).
			WithSuggestion(`add one with: myco track add --id %s --step "..."`, t.ID)
	}
	var names []string
	for i := range t.Steps {
		for _, s := range steps {
			if s == &t.Steps[i] {
				names = append(names, strconv.Itoa(i+1)+" "+strconv.Quote(s.Title))
			}
		}
	}
	return nil, Errf(CodeInvalidArgument, "%d steps go on at the same time: %s", len(steps), strings.Join(names, ", ")).
		WithSuggestion("say which one: --step <number>")
}

// Step finds a step by its id or its number (1 is the first); "" is the
// one in hand (an error when there are several).
func (t *Track) Step(ref string) (*TrackStep, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return t.OneOf(t.InHand())
	}
	if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(t.Steps) {
		return &t.Steps[n-1], nil
	}
	for i := range t.Steps {
		if t.Steps[i].ID == ref {
			return &t.Steps[i], nil
		}
	}
	return nil, Errf(CodeNotFound, "%s has no step %q", t.ID, ref).
		WithSuggestion("steps go by number (1 is the first) or id: myco track show --id %s", t.ID)
}

// Settle puts the track in order after a change: the first open step is in
// hand with those that go on together with it, a person's step waits for
// them, and with none left it is done.
func (t *Track) Settle(now time.Time) {
	t.UpdatedAt, t.WaitingFor = now, ""
	if t.State == TrackDropped {
		return
	}
	if len(t.Steps) > 0 {
		t.Steps[0].Together = false // there is none before it
	}
	cur := t.InHand()
	for i := range t.Steps {
		if s := &t.Steps[i]; s.State == TrackStepDoing && !slices.Contains(cur, s) {
			s.State, s.StartedAt = TrackStepTodo, nil
		}
	}
	if len(cur) == 0 {
		if t.State != TrackDone {
			t.State, t.EndedAt = TrackDone, &now
		}
		return
	}
	t.State, t.EndedAt, t.Outcome = TrackActive, nil, ""
	for _, s := range cur {
		if s.State != TrackStepDoing {
			s.State, s.StartedAt = TrackStepDoing, &now
			if s.Person() {
				s.Round++
			}
		}
		if s.Person() && s.Returned == nil && s.Round == 0 {
			s.Round = 1
		}
	}
	if w := t.Waiting(); len(w) > 0 && w[0] == cur[0] {
		t.WaitingFor = cur[0].Who
	}
}

// Finish ticks (or skips) a step.
func (s *TrackStep) Finish(now time.Time, state, by, note string) {
	s.State, s.By, s.DoneAt, s.Returned = state, by, &now, nil
	if note != "" {
		s.Note = note
	}
}

// Reopen puts a step back to do, as if it had not been done.
func (s *TrackStep) Reopen() {
	s.State, s.By, s.Approved, s.DoneAt, s.StartedAt, s.Returned = TrackStepTodo, "", false, nil, nil, nil
}

// CleanTrackText checks a title or note: one line for a title, plain text.
func CleanTrackText(what, v string, max int, required bool) (string, error) {
	v = strings.TrimSpace(v)
	if max == MaxTrackTitle {
		v = strings.Join(strings.Fields(v), " ")
	}
	switch {
	case v == "" && required:
		return "", Errf(CodeInvalidArgument, "%s is required", what)
	case utf8.RuneCountInString(v) > max:
		return "", Errf(CodeInvalidArgument, "%s is too long (%d characters at most)", what, max)
	case IsSealed(v):
		return "", Errf(CodeInvalidArgument, "%s must be plain text", what)
	}
	return v, nil
}

// CleanTrackLink checks what a step points at: a web address or a message id.
func CleanTrackLink(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || (strings.HasPrefix(v, "msg_") && len(v) <= 128 && !strings.ContainsAny(v, " /?#")) {
		return v, nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(v) > 2048 {
		return "", Errf(CodeInvalidArgument, "a link is an http or https address, or a message's id (msg_...)")
	}
	return u.String(), nil
}

// TrackFilter selects tracks. Ended ones are left out unless they ended
// after EndedAfter (zero with All: every one).
type TrackFilter struct {
	Agent, Project string
	All            bool
	EndedAfter     time.Time
}

// TrackRepository keeps tracks.
type TrackRepository interface {
	// Create stores a new one; conflict when its agent has too many going.
	Create(ctx context.Context, t *Track) error
	Get(ctx context.Context, id string) (*Track, error)
	// List returns them, last changed first.
	List(ctx context.Context, f TrackFilter) ([]*Track, error)
	// Mutate reads, changes and stores one in a single transaction.
	Mutate(ctx context.Context, id string, fn func(*Track) error) (*Track, error)
}
