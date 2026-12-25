package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// TrackService keeps what agents are pushing forward (推进中的事): each a
// few steps, ticked by the agent as they get done, and by a person where
// their OK is needed. The App shows them above the agent's chat.
type TrackService struct {
	repo     domain.TrackRepository
	agents   domain.AgentRepository
	members  domain.MemberRepository
	messages *MessageService
	projects *ProjectService
	bus      *EventBus
	ids      IDGenerator
	clock    Clock
}

func NewTrackService(repo domain.TrackRepository, agents domain.AgentRepository, members domain.MemberRepository, messages *MessageService, projects *ProjectService, bus *EventBus, ids IDGenerator, clock Clock) *TrackService {
	return &TrackService{repo, agents, members, messages, projects, bus, ids, clock}
}

// recentTracks is how long an ended track still shows as recent.
const recentTracks = 3 * 24 * time.Hour

// TrackStepInput describes a new step.
type TrackStepInput struct{ Title, Who, Note, Link string }

// TrackStart is a new track.
type TrackStart struct {
	Title, Project string
	Steps          []TrackStepInput
}

// TrackChange is one change by the track's agent.
type TrackChange struct {
	// Action: done, skip, back, note, ask, set, add, close.
	Action string
	// Step is a number (1 is the first) or an id; "" the one in hand.
	Step       string
	Title      *string
	StepTitle  *string
	Who        *string
	Note, Link *string
	// NextNote and NextLink go on the step that follows a finished one.
	NextNote, NextLink string
	// Steps to add, after step Step ("" the end).
	Steps []TrackStepInput
	// Dropped ends it as not going on, instead of done.
	Dropped bool
}

// TrackDecision is a person's answer to the step that waits for them.
type TrackDecision struct {
	Step    string
	Round   int
	Approve bool
	Note    string
	// Body is what the agent is told, in the person's own language ("" a
	// plain English line).
	Body string
}

// List returns the tracks by may see, last changed first. state: active
// (default), recent (and those ended in the last days), all.
func (s *TrackService) List(ctx context.Context, by Actor, agent, project, state string) ([]*domain.Track, error) {
	f := domain.TrackFilter{Agent: agent, Project: project}
	switch state {
	case "", "active":
	case "recent":
		f.EndedAfter = s.clock.Now().Add(-recentTracks)
	case "all":
		f.All = true
	default:
		return nil, domain.Errf(domain.CodeInvalidArgument, "state must be active, recent or all")
	}
	ts, err := s.repo.List(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]*domain.Track, 0, len(ts))
	see := s.viewer(ctx, by)
	for _, t := range ts {
		if see(t) {
			out = append(out, t)
		}
	}
	return out, ctx.Err()
}

// Get returns one.
func (s *TrackService) Get(ctx context.Context, by Actor, id string) (*domain.Track, error) {
	t, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.viewer(ctx, by)(t) {
		return nil, domain.Errf(domain.CodeNotFound, "no such track").WithSuggestion("list them with: myco track list")
	}
	return t, nil
}

// viewer reports which tracks by may see: the agent's own, those of agents
// it owns, those of a project it sees, and those that name it. Each agent
// and project is looked up once.
func (s *TrackService) viewer(ctx context.Context, by Actor) func(*domain.Track) bool {
	owns, sees := map[string]bool{}, map[string]bool{}
	me := s.nameOf(by)
	return func(t *domain.Track) bool {
		if by.Manages() || (by.Agent != nil && t.Agent == me) {
			return true
		}
		if by.Member == nil && by.Agent == nil {
			return false
		}
		for i := range t.Steps {
			if t.Steps[i].Who == me {
				return true
			}
		}
		if _, ok := owns[t.Agent]; !ok {
			a, err := s.agents.Get(ctx, domain.AgentName(t.Agent))
			owns[t.Agent] = err == nil && by.Owns(a.Owner)
		}
		if owns[t.Agent] || t.Project == "" || s.projects == nil {
			return owns[t.Agent]
		}
		if _, ok := sees[t.Project]; !ok {
			_, err := s.projects.Get(ctx, by, t.Project)
			sees[t.Project] = err == nil
		}
		return sees[t.Project]
	}
}

// nameOf is how by is written on a step: an agent's name, a person's sender.
func (s *TrackService) nameOf(by Actor) string {
	switch {
	case by.Agent != nil:
		return string(by.Agent.Name)
	case by.Member != nil:
		return string(ConsoleSender(by.Member.Name))
	}
	return string(ConsoleSender(""))
}

// who checks whom a step names and returns the name to store: an agent or
// its alias, a person ("@console:ann" or just "ann"), "owner" for the
// agent's owner, "me" for the agent itself.
func (s *TrackService) who(ctx context.Context, a *domain.Agent, v string) (string, error) {
	v = strings.TrimSpace(v)
	// "@web" and "@owner" too, as they are written in a step's title; a
	// person's sender keeps its @.
	if !strings.HasPrefix(v, ConsoleSenderPrefix) {
		v = strings.TrimPrefix(v, "@")
	}
	switch v {
	case "", "me", string(a.Name):
		return "", nil
	case "owner":
		if a.Owner == "" {
			return "", domain.Errf(domain.CodeInvalidArgument, "%s has no owner on this hub", a.Name).
				WithSuggestion("name the person: @console:<name>")
		}
		m, err := s.members.Get(ctx, a.Owner)
		if err != nil {
			return "", err
		}
		return string(ConsoleSender(m.Name)), nil
	}
	if name, ok := strings.CutPrefix(v, ConsoleSenderPrefix); ok {
		if name == "" || len(v) > 128 {
			return "", domain.Errf(domain.CodeInvalidArgument, "whose step is it: %q names nobody", v)
		}
		return v, nil
	}
	if r, _, err := (aliasResolver{agents: s.agents, aliases: s.messages.aliases}).resolve(ctx, domain.AgentName(v)); err == nil {
		if r.Name == a.Name {
			return "", nil
		}
		return string(r.Name), nil
	}
	if m, err := s.members.GetByName(ctx, strings.ToLower(v)); err == nil && m.Active() {
		return string(ConsoleSender(m.Name)), nil
	}
	return "", domain.Errf(domain.CodeInvalidArgument, "no agent or person here is called %q", v).
		WithSuggestion("an agent goes by its name, a person by their sender (@console:ann), your owner by @owner")
}

func (s *TrackService) newSteps(ctx context.Context, a *domain.Agent, in []TrackStepInput) ([]domain.TrackStep, error) {
	out := make([]domain.TrackStep, 0, len(in))
	for i, x := range in {
		st := domain.TrackStep{ID: s.ids.New("stp"), State: domain.TrackStepTodo}
		var err error
		if st.Title, err = domain.CleanTrackText(fmt.Sprintf("the title of step %d", i+1), x.Title, domain.MaxTrackTitle, true); err != nil {
			return nil, err
		}
		if st.Who, err = s.who(ctx, a, x.Who); err != nil {
			return nil, err
		}
		if st.Note, err = domain.CleanTrackText("a note", x.Note, domain.MaxTrackNote, false); err != nil {
			return nil, err
		}
		if st.Link, err = domain.CleanTrackLink(x.Link); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func tooManySteps() error {
	return domain.Errf(domain.CodeInvalidArgument, "a track has %d steps at most", domain.MaxTrackSteps).
		WithSuggestion("keep steps to what a person would want to see; split what is really several things")
}

// Start begins one. Only agents push things forward here.
func (s *TrackService) Start(ctx context.Context, a *domain.Agent, in TrackStart, dry bool) (*domain.Track, error) {
	title, err := domain.CleanTrackText("a title", in.Title, domain.MaxTrackTitle, true)
	if err != nil {
		return nil, err
	}
	if len(in.Steps) == 0 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "at least one step is needed").
			WithSuggestion("give the steps you know now; add more as you go (myco track add)")
	}
	if len(in.Steps) > domain.MaxTrackSteps {
		return nil, tooManySteps()
	}
	project := ""
	if strings.TrimSpace(in.Project) != "" {
		if project, err = s.messages.checkProject(ctx, a, strings.TrimSpace(in.Project)); err != nil {
			return nil, err
		}
	}
	steps, err := s.newSteps(ctx, a, in.Steps)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	t := &domain.Track{ID: s.ids.New("trk"), Agent: string(a.Name), Project: project, Title: title, State: domain.TrackActive, Steps: steps, CreatedAt: now}
	t.Settle(now)
	if dry {
		return t, nil
	}
	if err := s.repo.Create(ctx, t); err != nil {
		return nil, err
	}
	s.bus.Publish(ctx, domain.TrackChanged{Track: t})
	return t, nil
}

// Change applies one change by the track's agent.
func (s *TrackService) Change(ctx context.Context, a *domain.Agent, id string, in TrackChange, dry bool) (*domain.Track, error) {
	// Names are looked up first: the change itself runs in a transaction.
	who := ""
	var err error
	if in.Who != nil {
		if who, err = s.who(ctx, a, *in.Who); err != nil {
			return nil, err
		}
	}
	added, err := s.newSteps(ctx, a, in.Steps)
	if err != nil {
		return nil, err
	}
	return s.mutate(ctx, id, dry, func(t *domain.Track, now time.Time) error {
		if t.Agent != string(a.Name) {
			return domain.Errf(domain.CodePermissionDenied, "%s is %s's: only it updates it", id, t.Agent)
		}
		return change(t, now, in, who, added)
	})
}

func change(t *domain.Track, now time.Time, in TrackChange, who string, added []domain.TrackStep) error {
	if t.State == domain.TrackDropped {
		return domain.Errf(domain.CodeInvalidState, "%s was given up", t.ID).WithSuggestion("start a new one: myco track start")
	}
	note, link := "", ""
	var err error
	if in.Note != nil {
		if note, err = domain.CleanTrackText("a note", *in.Note, domain.MaxTrackNote, false); err != nil {
			return err
		}
	}
	if in.Link != nil {
		if link, err = domain.CleanTrackLink(*in.Link); err != nil {
			return err
		}
	}
	put := func(st *domain.TrackStep) {
		if in.Note != nil {
			st.Note = note
		}
		if in.Link != nil {
			st.Link = link
		}
	}
	switch in.Action {
	case "add":
		if len(added) == 0 {
			return domain.Errf(domain.CodeInvalidArgument, "which step to add: give --step")
		}
		if len(t.Steps)+len(added) > domain.MaxTrackSteps {
			return tooManySteps()
		}
		at := len(t.Steps)
		if in.Step != "" {
			after, err := t.Step(in.Step)
			if err != nil {
				return err
			}
			for i := range t.Steps {
				if t.Steps[i].ID == after.ID {
					at = i + 1
				}
			}
		}
		t.Steps = append(t.Steps[:at:at], append(added, t.Steps[at:]...)...)
	case "set":
		if in.Title != nil {
			if t.Title, err = domain.CleanTrackText("a title", *in.Title, domain.MaxTrackTitle, true); err != nil {
				return err
			}
		}
		if in.StepTitle == nil && in.Who == nil && in.Note == nil && in.Link == nil {
			if in.Title == nil {
				return domain.Errf(domain.CodeInvalidArgument, "nothing to change")
			}
			break
		}
		st, err := t.Step(in.Step)
		if err != nil {
			return err
		}
		if in.StepTitle != nil {
			if st.Title, err = domain.CleanTrackText("a step's title", *in.StepTitle, domain.MaxTrackTitle, true); err != nil {
				return err
			}
		}
		if in.Who != nil && st.Who != who {
			st.Who, st.Returned = who, nil
			if st.Person() && st.State == domain.TrackStepDoing {
				st.Round++ // someone new is asked
			}
		}
		put(st)
	case "note":
		if in.Note == nil && in.Link == nil {
			return domain.Errf(domain.CodeInvalidArgument, "say how it stands: give a note or a link")
		}
		st, err := t.Step(in.Step)
		if err != nil {
			return err
		}
		put(st)
	case "ask":
		st := t.Current()
		if st == nil || !st.Person() {
			return domain.Errf(domain.CodeInvalidState, "the step in hand is not a person's").
				WithSuggestion("give it to one first: myco track set --id %s --who @console:<name>", t.ID)
		}
		if st.Returned != nil {
			st.Returned = nil
			st.Round++
		}
		put(st)
	case "done", "skip":
		st, err := t.Step(in.Step)
		if err != nil {
			return err
		}
		if st.State == domain.TrackStepDone || st.State == domain.TrackStepSkipped {
			return domain.Errf(domain.CodeInvalidState, "%q is already %s", st.Title, st.State).
				WithSuggestion("to do it again: myco track back --id %s --step %s", t.ID, st.ID)
		}
		if in.Link != nil {
			st.Link = link
		}
		state := domain.TrackStepDone
		if in.Action == "skip" {
			state = domain.TrackStepSkipped
		}
		st.Finish(now, state, t.Agent, note)
		if in.NextNote != "" || in.NextLink != "" {
			next := t.Current()
			if next == nil {
				return domain.Errf(domain.CodeInvalidState, "no step follows: nothing to put the next step's note on")
			}
			if in.NextNote != "" {
				if next.Note, err = domain.CleanTrackText("a note", in.NextNote, domain.MaxTrackNote, false); err != nil {
					return err
				}
			}
			if in.NextLink != "" {
				if next.Link, err = domain.CleanTrackLink(in.NextLink); err != nil {
					return err
				}
			}
		}
	case "back":
		if in.Step == "" {
			return domain.Errf(domain.CodeInvalidArgument, "back to which step: give its number or id")
		}
		st, err := t.Step(in.Step)
		if err != nil {
			return err
		}
		from := false
		for i := range t.Steps {
			x := &t.Steps[i]
			from = from || x.ID == st.ID
			// Skipped ones stay skipped, unless it goes back to one.
			if from && (x.State != domain.TrackStepSkipped || x.ID == st.ID) {
				x.Reopen()
			}
		}
		put(st)
	case "close":
		if t.State != domain.TrackActive {
			return domain.Errf(domain.CodeInvalidState, "%s has already ended", t.ID)
		}
		end(t, now, in.Dropped, t.Agent, note)
	default:
		return domain.Errf(domain.CodeInvalidArgument, "unknown change %q", in.Action)
	}
	return nil
}

// end ends a track with steps left: given up, or done (the rest was not
// needed after all and counts as skipped).
func end(t *domain.Track, now time.Time, dropped bool, by, outcome string) {
	t.State, t.EndedAt, t.Outcome = domain.TrackDropped, &now, outcome
	if dropped {
		return
	}
	t.State = domain.TrackDone
	for i := range t.Steps {
		if st := &t.Steps[i]; st.State == domain.TrackStepTodo || st.State == domain.TrackStepDoing {
			st.Finish(now, domain.TrackStepSkipped, by, "")
		}
	}
}

func (s *TrackService) mutate(ctx context.Context, id string, dry bool, fn func(*domain.Track, time.Time) error) (*domain.Track, error) {
	was := ""
	do := func(t *domain.Track) error {
		now := s.clock.Now().UTC()
		was = t.AskRef()
		if err := fn(t, now); err != nil {
			return err
		}
		t.Settle(now)
		return nil
	}
	if dry {
		t, err := s.repo.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return t, do(t)
	}
	t, err := s.repo.Mutate(ctx, id, do)
	if err != nil {
		return nil, err
	}
	s.bus.Publish(ctx, domain.TrackChanged{Track: t, Was: was})
	return t, nil
}

// person checks that by is a person who may answer for or end t: the one
// the step names, the agent's owner, or someone who runs the workspace. A
// superagent does not give a person's OK for them.
func (s *TrackService) person(ctx context.Context, by Actor, t *domain.Track) error {
	if by.Agent != nil || by.Via != nil {
		return domain.Errf(domain.CodePermissionDenied, "only the person themselves can decide this, in the App")
	}
	if by.Manages() || (by.Member != nil && t.WaitingFor == s.nameOf(by)) {
		return nil
	}
	if a, err := s.agents.Get(ctx, domain.AgentName(t.Agent)); err == nil && by.Owns(a.Owner) {
		return nil
	}
	return domain.Errf(domain.CodePermissionDenied, "this waits for %s", strings.TrimPrefix(t.WaitingFor, ConsoleSenderPrefix))
}

// Decide is a person's answer: an OK ticks the step and the next one is in
// hand; wanting changes gives the step back to the agent. Either way the
// agent gets a task saying so, so that it carries on.
func (s *TrackService) Decide(ctx context.Context, by Actor, device, id string, in TrackDecision) (*domain.Track, error) {
	note, err := domain.CleanTrackText("a note", in.Note, domain.MaxTrackNote, !in.Approve)
	if err != nil {
		return nil, err
	}
	t, err := s.Get(ctx, by, id)
	if err != nil {
		return nil, err
	}
	if err := s.person(ctx, by, t); err != nil {
		return nil, err
	}
	me := string(ConsoleSender(device))
	step, round := "", 0
	t, err = s.mutate(ctx, id, false, func(t *domain.Track, now time.Time) error {
		st := t.Current()
		if t.WaitingFor == "" || st.ID != in.Step || (in.Round != 0 && in.Round != st.Round) {
			return domain.Errf(domain.CodeConflict, "this step no longer waits for an answer").
				WithSuggestion("look at where it stands now")
		}
		step, round = st.Title, st.Round
		if in.Approve {
			st.Finish(now, domain.TrackStepDone, me, note)
			st.Approved = true
			return nil
		}
		st.Returned = &domain.TrackReturned{By: me, Note: note, At: now}
		return nil
	})
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(in.Body)
	if body == "" {
		verb := "Approved"
		if !in.Approve {
			verb = "Changes wanted on"
		}
		body = fmt.Sprintf("%s “%s” (%s, %s)", verb, step, t.Title, t.ID)
		if note != "" {
			body += ": " + note
		}
	}
	return t, s.tell(ctx, by, device, t, body, fmt.Sprintf("track:%s:%s:%d", t.ID, in.Step, round))
}

// Drop ends a track a person no longer wants pushed forward, and tells its
// agent.
func (s *TrackService) Drop(ctx context.Context, by Actor, device, id, body string) (*domain.Track, error) {
	t, err := s.Get(ctx, by, id)
	if err != nil {
		return nil, err
	}
	if err := s.person(ctx, by, t); err != nil {
		return nil, err
	}
	t, err = s.mutate(ctx, id, false, func(t *domain.Track, now time.Time) error {
		if t.State != domain.TrackActive {
			return domain.Errf(domain.CodeInvalidState, "it has already ended")
		}
		end(t, now, true, "", "")
		return nil
	})
	if err != nil {
		return nil, err
	}
	if body = strings.TrimSpace(body); body == "" {
		body = fmt.Sprintf("Stop pushing “%s” forward (%s)", t.Title, t.ID)
	}
	return t, s.tell(ctx, by, device, t, body, "track:"+t.ID+":drop")
}

// tell sends the agent the person's answer as a task from them.
func (s *TrackService) tell(ctx context.Context, by Actor, device string, t *domain.Track, body, key string) error {
	in := SendInput{To: t.Agent, Type: string(domain.TypeTask), Body: body, Project: t.Project, IdempotencyKey: key}
	_, err := s.messages.SendFromMember(ctx, device, by.MemberID(), in)
	if err != nil && t.Project != "" {
		// It left the project, or that is archived: told outside it.
		in.Project = ""
		_, err = s.messages.SendFromMember(ctx, device, by.MemberID(), in)
	}
	if err != nil {
		slog.Warn("telling the agent about its track failed", "track", t.ID, "code", domain.CodeOf(err))
		return domain.Errf(domain.CodeInvalidState, "saved, but %s could not be told: %s", t.Agent, err.Error()).
			WithSuggestion("write to it yourself")
	}
	return nil
}

// TrackNotices tells a person a track waits for their OK, and settles it
// once it no longer does.
type TrackNotices struct{ Person PersonOf }

func (TrackNotices) Name() string { return "tracks" }

func (s TrackNotices) Notices(ctx context.Context, e domain.Event) NoticeChange {
	ev, ok := e.(domain.TrackChanged)
	if !ok || ev.Track == nil {
		return NoticeChange{}
	}
	t, now := ev.Track, ev.Track.AskRef()
	var out NoticeChange
	if ev.Was == now {
		return out
	}
	if ev.Was != "" {
		out.Resolve = append(out.Resolve, NoticeSettled{Ref: ev.Was})
	}
	if now == "" || s.Person == nil {
		return out
	}
	if who := s.Person(ctx, t.WaitingFor); who != "" {
		out.Add = append(out.Add, &domain.Notice{Recipient: who, Key: now, Ref: now, Kind: domain.NoticeDecision,
			Target: "agent:" + t.Agent, Project: t.Project, Actor: t.Agent, Subject: t.Current().Title + " · " + t.Title})
	}
	return out
}
