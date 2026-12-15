package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

const (
	MaxEnabledWakes  = 10
	MaxDailyWakes    = 48
	WakeApprovalKind = "wake"
	MaxWakeBusyDelay = 30 * time.Minute
)

type WakeService struct {
	autos     *AutomationService
	agents    domain.AgentRepository
	settings  domain.SettingRepository
	members   domain.MemberRepository
	approvals *SuperagentService
	projects  *ProjectService
	machines  *MachineService
	bus       *EventBus
	watches   *WatchService
	overview  *OverviewService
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

type WakeChange struct {
	Automation         *AutomationOut
	ApprovalID, Status string
	Run                *domain.AutomationRun
}

func NewWakeService(a *AutomationService, agents domain.AgentRepository, settings domain.SettingRepository, members domain.MemberRepository, approvals *SuperagentService, projects *ProjectService, machines *MachineService, bus *EventBus) *WakeService {
	s := &WakeService{autos: a, agents: agents, settings: settings, members: members, approvals: approvals, projects: projects, machines: machines, bus: bus}
	a.wakes = s
	approvals.SetTyped(WakeApprovalKind, s)
	return s
}

// SetOverview shares the App's live/stale window (runner versus session).
func (s *WakeService) SetOverview(o *OverviewService) { s.overview = o }

// What a wake does when it comes due while its agent is busy on a task.
const (
	// WakeBusyQueue (the default): delivered at once as a task in its
	// inbox, taken when the agent is free, as a person's message is.
	WakeBusyQueue = "queue"
	// WakeBusySteer: delivered into the task it is busy on, as a steer
	// (a normal task when it is not busy).
	WakeBusySteer = "steer"
	// WakeBusySkip: put off while it is busy (one-offs retry every minute,
	// MaxWakeBusyDelay at most; a recurring one skips this time).
	WakeBusySkip = "skip"
)

// WakeBusy is w's busy policy. Wakes made before it was kept (hubs before
// v0.24.20) have only SkipIfBusy, which was then the default.
func WakeBusy(w *domain.Automation) string {
	if b := w.Inputs["wake_busy"]; b != "" {
		return b
	}
	if w.SkipIfBusy {
		return WakeBusySkip
	}
	return WakeBusyQueue
}

func (s *WakeService) busyTask(m *domain.Message, a *domain.Agent, now time.Time) bool {
	if m.Type != domain.TypeTask || m.Status.Terminal() || m.Status == domain.StatusHeld || m.Asking != "" {
		return false
	}
	window := 10 * time.Minute
	if s.overview != nil {
		window = s.overview.staleAfter(a)
	}
	at := m.LastActive()
	// A stale queued task cannot be made busy again by unrelated updates.
	if m.Status == domain.StatusQueued {
		at = m.CreatedAt
	}
	if at.IsZero() {
		at = m.CreatedAt
	}
	return !at.IsZero() && now.Before(at.Add(window))
}

func (s *WakeService) target(ctx context.Context, by Actor, target string) (*domain.Agent, error) {
	if by.Agent != nil {
		if target != "" && target != string(by.Agent.Name) {
			return nil, domain.Errf(domain.CodePermissionDenied, "an agent may schedule only its own wakeups")
		}
		target = string(by.Agent.Name)
	}
	a, e := s.agents.Get(ctx, domain.AgentName(target))
	if e != nil {
		return nil, e
	}
	if a.Kind() != domain.KindAgent {
		return nil, domain.Errf(domain.CodeInvalidArgument, "wakeups require an ordinary agent")
	}
	if by.Agent == nil && (by.Via != nil || !by.Owns(a.Owner)) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only this agent's owner may schedule its wakeups")
	}
	return a, nil
}
func (s *WakeService) Policy(ctx context.Context, by Actor, target string, value *string, dry bool) (string, error) {
	// Policy is the person's decision, never the agent's or a superagent's.
	if by.Agent != nil || by.Via != nil {
		return "", domain.Errf(domain.CodePermissionDenied, "only the agent's owner may set wake policy")
	}
	a, e := s.target(ctx, by, target)
	if e != nil {
		return "", e
	}
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	if value != nil {
		if *value != "allow" && *value != "ask" && *value != "off" {
			return "", domain.Errf(domain.CodeInvalidArgument, "policy must be allow, ask, or off")
		}
		if !dry {
			if e = s.settings.Set(ctx, "wake-policy:"+a.ID, *value); e != nil {
				return "", e
			}
			all, err := s.autos.repo.List(ctx)
			if err != nil {
				return "", err
			}
			for _, w := range all {
				if w.Kind == "wake" && w.Inputs["wake_agent_id"] == a.ID && w.CondCmd != "" {
					if err = s.syncConditionLocked(ctx, w); err != nil {
						return "", err
					}
				}
			}
		}
		return *value, nil
	}
	return s.policy(ctx, a)
}
func (s *WakeService) policy(ctx context.Context, a *domain.Agent) (string, error) {
	p, e := s.settings.Get(ctx, "wake-policy:"+a.ID)
	if p == "" {
		p = "allow"
	}
	return p, e
}
func (s *WakeService) coordinator(ctx context.Context, by Actor, a *domain.Automation) bool {
	if by.Agent == nil || a.Project == "" || s.projects == nil {
		return false
	}
	p, e := s.projects.load(ctx, a.Project)
	return e == nil && !p.Project.Archived && p.member(a.To) != nil && p.coordinates(by.Agent)
}
func (s *WakeService) canSee(ctx context.Context, by Actor, a *domain.Automation) bool {
	if a.Kind != "wake" {
		return false
	}
	if by.Agent == nil && by.Via == nil && by.Manages() {
		return true
	}
	if by.Agent != nil && a.Inputs["wake_coordinator_id"] != "" && a.Inputs["wake_coordinator_id"] == by.Agent.ID {
		return true // A creator may still pause/remove a wake after scope is revoked.
	}
	target, err := s.agents.Get(ctx, a.To)
	if err != nil {
		return domain.IsCode(err, domain.CodeNotFound) && by.Agent == nil && by.Via == nil && by.Owns(a.OwnerID)
	}
	if a.Inputs["wake_agent_id"] != target.ID {
		return by.Agent == nil && by.Via == nil && by.Owns(a.OwnerID)
	}
	if by.Agent != nil {
		return by.Agent.ID == target.ID || a.Inputs["wake_coordinator_id"] == by.Agent.ID || s.coordinator(ctx, by, a)
	}
	return by.Via == nil && by.Owns(target.Owner)
}
func (s *WakeService) Get(ctx context.Context, by Actor, id string) (*AutomationOut, error) {
	a, e := s.autos.repo.Get(ctx, id)
	if e != nil {
		return nil, e
	}
	if !s.canSee(ctx, by, a) {
		return nil, domain.Errf(domain.CodeNotFound, "wake not found")
	}
	o := &AutomationOut{Automation: a}
	rs, e := s.autos.repo.Runs(ctx, id, 1)
	if e != nil {
		return nil, e
	}
	if len(rs) > 0 {
		o.LastRun = rs[0]
	}
	return o, nil
}

// Note reads only the caller's own wake, fenced by immutable agent identity.
// Coordinator visibility of project wakes does not grant this lookup.
func (s *WakeService) Note(ctx context.Context, by Actor, id string) (*domain.Automation, error) {
	w, err := s.autos.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if by.Agent == nil || w.Kind != "wake" || w.To != by.Agent.Name || w.Inputs["wake_agent_id"] != by.Agent.ID {
		return nil, domain.Errf(domain.CodeNotFound, "wake not found")
	}
	return w, nil
}
func (s *WakeService) List(ctx context.Context, by Actor, target string) ([]*AutomationOut, error) {
	return s.ListInProject(ctx, by, target, "")
}
func (s *WakeService) ListInProject(ctx context.Context, by Actor, target, project string) ([]*AutomationOut, error) {
	if by.Agent != nil && target != "" && target != string(by.Agent.Name) {
		// Coordinators may explicitly inspect project members' wakeups.
		all, e := s.autos.repo.List(ctx)
		if e != nil {
			return nil, e
		}
		out := []*AutomationOut{}
		for _, a := range all {
			if string(a.To) == target && (project == "" || a.Project == project) && s.canSee(ctx, by, a) {
				o, e := s.Get(ctx, by, a.ID)
				if e != nil {
					return nil, e
				}
				out = append(out, o)
			}
		}
		if len(out) == 0 {
			return nil, domain.Errf(domain.CodePermissionDenied, "other agents' personal wakeups are private")
		}
		return out, nil
	}
	all, e := s.autos.repo.List(ctx)
	if e != nil {
		return nil, e
	}
	out := []*AutomationOut{}
	for _, a := range all {
		if (target == "" || string(a.To) == target) && (project == "" || a.Project == project) && s.canSee(ctx, by, a) {
			o, e := s.Get(ctx, by, a.ID)
			if e != nil {
				return nil, e
			}
			out = append(out, o)
		}
	}
	return out, nil
}
func wakeDate(text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	t, e := time.Parse(time.RFC3339, text)
	if e != nil {
		return t, domain.Errf(domain.CodeInvalidArgument, "wake dates must be RFC3339 timestamps with a time zone")
	}
	return t.UTC(), nil
}
func (s *WakeService) prepare(ctx context.Context, a *domain.Agent, in WakeInput) (*domain.Automation, error) {
	return s.prepareExcept(ctx, a, in, "")
}

// prepareExcept is prepare for a wake that replaces wake `except` (an edit):
// that one does not count against the agent's limit.
func (s *WakeService) prepareExcept(ctx context.Context, a *domain.Agent, in WakeInput, except string) (*domain.Automation, error) {
	now := s.autos.clock.Now()
	if strings.TrimSpace(in.Note) == "" || len(in.Note) > domain.MaxAutomationBody || domain.IsSealed(in.Note) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "a wake needs a self-contained plain-text note, at most 8192 bytes")
	}
	if in.InSec != 0 {
		if in.Cron != "" || in.At != "" || in.InSec < 60 || in.InSec > 90*24*3600 {
			return nil, domain.Errf(domain.CodeInvalidArgument, "in_sec must be 60..7776000 and cannot accompany cron or at")
		}
		in.At = now.Add(time.Duration(in.InSec) * time.Second).Format(time.RFC3339Nano)
	}
	schedules := 0
	for _, v := range []string{in.Cron, in.At, in.Command} {
		if v != "" {
			schedules++
		}
	}
	if schedules != 1 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "choose exactly one cron, at, or cmd schedule")
	}
	if in.Command == "" && (in.EverySec != 0 || in.Match != "" || in.CooldownSec != nil || in.EachMatch) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "every, match, cooldown and each_match require cmd")
	}
	if in.Busy == "" {
		in.Busy = WakeBusyQueue
	}
	if in.Busy != WakeBusySkip && in.Busy != WakeBusyQueue && in.Busy != WakeBusySteer {
		return nil, domain.Errf(domain.CodeInvalidArgument, "busy must be queue, steer or skip")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Wakeup"
	}
	if len([]rune(name)) > domain.MaxAutomationName {
		return nil, domain.Errf(domain.CodeInvalidArgument, "wake name is too long")
	}
	w := &domain.Automation{Kind: "wake", Name: name, Body: in.Note, To: a.Name, From: a.Name, OwnerID: a.Owner, CreatedBy: string(a.Name), Project: in.Project, Cron: in.Cron, TZ: in.TZ, SkipIfBusy: in.Busy == WakeBusySkip, Enabled: true, CreatedAt: now, UpdatedAt: now}
	w.Inputs = map[string]string{"wake_agent_id": a.ID, "wake_busy": in.Busy}
	if a.Owner != "" {
		m, e := s.members.Get(ctx, a.Owner)
		if e != nil {
			return nil, e
		}
		if !m.Active() {
			return nil, domain.Errf(domain.CodePermissionDenied, "agent owner is inactive")
		}
		w.Owner = m.Name
	}
	var e error
	w.StartsAt, e = wakeDate(in.Starts)
	if e != nil {
		return nil, e
	}
	w.EndsAt, e = wakeDate(in.Ends)
	if e != nil {
		return nil, e
	}
	if in.At != "" {
		w.StartsAt, e = wakeDate(in.At)
		if e != nil {
			return nil, e
		}
		w.Once = true
		if w.StartsAt.Before(now.Add(time.Minute)) || w.StartsAt.After(now.Add(90*24*time.Hour)) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "one-off wake must be 1 minute to 90 days ahead")
		}
		if in.Starts != "" {
			return nil, domain.Errf(domain.CodeInvalidArgument, "at and starts cannot be combined")
		}
	}
	if !w.EndsAt.IsZero() && (!w.EndsAt.After(now) || !w.StartsAt.IsZero() && !w.StartsAt.Before(w.EndsAt)) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "ends must be in the future and after starts")
	}
	if in.Cron != "" {
		sc, e := domain.ParseSchedule(in.Cron, in.TZ)
		if e != nil {
			return nil, e
		}
		if e = sc.CheckSpacingAtLeast(30 * time.Minute); e != nil {
			return nil, e
		}
	}
	if in.Project != "" {
		if _, e = s.autos.messages.checkProject(ctx, a, in.Project); e != nil {
			return nil, e
		}
	}
	if e = s.limit(ctx, a.Name, except); e != nil {
		return nil, e
	}
	s.autos.schedule(w, now)
	if in.Command != "" {
		if e = s.prepareCondition(a, in, w); e != nil {
			return nil, e
		}
	}
	if w.NextRunAt.IsZero() && w.CondCmd == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "schedule has no run in the active period")
	}
	return w, nil
}
func (s *WakeService) limit(ctx context.Context, a domain.AgentName, exclude string) error {
	all, e := s.autos.repo.List(ctx)
	if e != nil {
		return e
	}
	agent, e := s.agents.Get(ctx, a)
	if e != nil {
		return e
	}
	n := 0
	for _, w := range all {
		if w.Kind == "wake" && w.To == a && w.Inputs["wake_agent_id"] == agent.ID && w.Enabled && w.ID != exclude {
			n++
		}
	}
	if n >= MaxEnabledWakes {
		return domain.Errf(domain.CodeRateLimited, "an agent may have at most 10 enabled wakeups").WithSuggestion("pause or remove a wakeup first")
	}
	return nil
}

type wakeIntent struct {
	AgentID       string    `json:"agent_id"`
	Owner         string    `json:"owner"`
	Input         WakeInput `json:"input"`
	Target        string    `json:"target,omitempty"`
	CoordinatorID string    `json:"coordinator_id,omitempty"`
	ProjectID     string    `json:"project_id,omitempty"`
}

func (s *WakeService) Create(ctx context.Context, by Actor, target string, in WakeInput, dry bool) (*WakeChange, error) {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	if by.Agent != nil && target != "" && target != string(by.Agent.Name) {
		return s.createProjectLocked(ctx, by.Agent, target, in, dry, "", nil)
	}
	a, e := s.target(ctx, by, target)
	if e != nil {
		return nil, e
	}
	return s.createLocked(ctx, by, a, in, dry, "")
}

// The approval card includes the note and the immutable schedule, rather than
// asking a person to approve an unexplained recurring instruction.
func wakeApprovalDescription(in WakeInput) string {
	if in.Busy == "" {
		in.Busy = WakeBusyQueue
	}
	schedule := in.At
	if in.Command != "" {
		cooldown := 1800
		if in.CooldownSec != nil {
			cooldown = *in.CooldownSec
		}
		mode := "edge"
		if in.EachMatch {
			mode = "each"
		}
		schedule = fmt.Sprintf("Command: %s\nMatch: %s\nEvery: %ds\nCooldown: %ds\nMode: %s", in.Command, in.Match, in.EverySec, cooldown, mode)
	}
	if in.InSec != 0 {
		schedule = fmt.Sprintf("%ds after approval", in.InSec)
	}
	if in.Cron != "" {
		zone := in.TZ
		if zone == "" {
			zone = "UTC"
		}
		schedule = in.Cron + " (" + zone + ")"
	}
	return fmt.Sprintf("Schedule: %s\nProject: %s\nStarts: %s\nEnds: %s\nBusy: %s\n\n%s", schedule, in.Project, in.Starts, in.Ends, in.Busy, in.Note)
}

func (s *WakeService) createLocked(ctx context.Context, by Actor, a *domain.Agent, in WakeInput, dry bool, approved string) (*WakeChange, error) {
	p, e := s.policy(ctx, a)
	if e != nil {
		return nil, e
	}
	if p == "off" {
		return nil, domain.Errf(domain.CodePermissionDenied, "wakeups are disabled by this agent's owner")
	}
	w, e := s.prepare(ctx, a, in)
	if e != nil {
		return nil, e
	}
	if dry {
		return &WakeChange{Status: "dry_run", Automation: &AutomationOut{Automation: w}}, nil
	}
	if by.Agent != nil && p == "ask" && approved == "" {
		if a.Owner == "" {
			return nil, domain.Errf(domain.CodeInvalidState, "wake approval requires an agent owner")
		}
		owner, e := s.members.Get(ctx, a.Owner)
		if e != nil {
			return nil, e
		}
		payload, _ := json.Marshal(wakeIntent{AgentID: a.ID, Owner: a.Owner, Input: in})
		apr, e := s.approvals.AskTyped(ctx, owner, a.Name, WakeApprovalKind, fmt.Sprintf("Schedule own wakeup %q", w.Name), wakeApprovalDescription(in), string(payload))
		if e != nil {
			return nil, e
		}
		return &WakeChange{Status: "pending", ApprovalID: apr.ID}, nil
	}
	w.ID = s.autos.ids.New("wak")
	w.ApprovedBy = approved
	if by.Agent == nil && w.ApprovedBy == "" {
		w.ApprovedBy = by.Name()
	}
	if e = s.autos.repo.Create(ctx, w); e != nil {
		return nil, e
	}
	if e = s.syncConditionLocked(ctx, w); e != nil {
		_ = s.autos.repo.Delete(ctx, w.ID)
		return nil, e
	}
	return &WakeChange{Status: "applied", Automation: &AutomationOut{Automation: w}}, nil
}
func (s *WakeService) Approve(ctx context.Context, apr *domain.Approval, by *domain.Member, narrow json.RawMessage) (string, error) {
	var in wakeIntent
	if json.Unmarshal([]byte(apr.Payload), &in) != nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "invalid wake request")
	}
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	if in.CoordinatorID != "" {
		coordinator, err := s.agents.Get(ctx, apr.Agent)
		if err != nil {
			return "", err
		}
		if by.ID != in.Owner || apr.Owner != in.Owner || coordinator.ID != in.CoordinatorID {
			return "", projectWakeDenied("wake ownership or coordinator changed; request approval again")
		}
		out, err := s.createProjectLocked(ctx, coordinator, in.Target, in.Input, false, apr.ID, &in)
		if err != nil {
			return "", err
		}
		return "Wakeup created: " + out.Automation.Automation.ID, nil
	}
	a, e := s.agents.Get(ctx, apr.Agent)
	if e != nil {
		return "", e
	}
	if a.ID != in.AgentID || a.Owner != in.Owner || by.ID != a.Owner {
		return "", domain.Errf(domain.CodePermissionDenied, "wake ownership changed; request approval again")
	}
	// Validate again before claiming: schedules, policy and enabled limits may change.
	p, e := s.policy(ctx, a)
	if e != nil {
		return "", e
	}
	if p == "off" {
		return "", domain.Errf(domain.CodePermissionDenied, "wakeups are disabled")
	}
	if _, e = s.prepare(ctx, a, in.Input); e != nil {
		return "", e
	}
	if e = s.approvals.approvals.Claim(ctx, apr.ID); e != nil {
		return "", e
	}
	out, e := s.createLocked(ctx, Actor{Agent: a}, a, in.Input, false, apr.ID)
	if e != nil {
		return "", e
	}
	return "Wakeup created: " + out.Automation.Automation.ID, nil
}
func (s *WakeService) Deny(context.Context, *domain.Approval) {}
func (s *WakeService) Change(ctx context.Context, by Actor, id, action string, dry bool) (*WakeChange, error) {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	o, e := s.Get(ctx, by, id)
	if e != nil {
		return nil, e
	}
	w := o.Automation
	self := by.Agent != nil && by.Agent.ID == w.Inputs["wake_agent_id"]
	creator := by.Agent != nil && by.Agent.ID == w.Inputs["wake_coordinator_id"]
	projectWake := w.Inputs["wake_coordinator_id"] != ""
	if creator && !self && action == "run" {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the member or its owner may run its wakeup").WithSuggestion("the creating coordinator may pause, resume or remove it")
	}
	if by.Agent != nil && !self && !creator && action != "pause" {
		return nil, domain.Errf(domain.CodePermissionDenied, "project coordinators may only pause another agent's wakeups")
	}
	if action == "resume" || action == "run" {
		a, e := s.agents.Get(ctx, w.To)
		if e != nil {
			return nil, e
		}
		if projectWake {
			_, project, err := s.projectWakeCoordinator(ctx, w, a)
			if err != nil {
				return nil, err
			}
			policy, err := s.policy(ctx, a)
			if err != nil {
				return nil, err
			}
			// The member controls its own wake; this gate applies to its coordinator.
			if creator && w.ApprovedBy == "" && (policy != "allow" || !project.Project.CoordinatorAutomations) {
				return nil, domain.Errf(domain.CodePermissionDenied, "this wakeup needs its owner's approval").WithSuggestion("create a new wake request for the owner's approval")
			}
		}
		p, e := s.policy(ctx, a)
		if e != nil {
			return nil, e
		}
		if p == "off" {
			return nil, domain.Errf(domain.CodePermissionDenied, "wakeups are disabled")
		}
		if self && p == "ask" && w.ApprovedBy == "" {
			return nil, domain.Errf(domain.CodePermissionDenied, "this wakeup needs its owner's approval; create a new request")
		}
	}
	out := &WakeChange{Status: "applied", Automation: o}
	switch action {
	case "pause":
		w.Enabled = false
		w.DisabledReason = "paused"
		w.NextRunAt = time.Time{}
	case "resume":
		if e = s.limit(ctx, w.To, w.ID); e != nil {
			return nil, e
		}
		if w.Once && !w.StartsAt.After(s.autos.clock.Now()) {
			return nil, domain.Errf(domain.CodeInvalidState, "one-off time has passed; add a new wakeup")
		}
		w.Enabled = true
		w.DisabledReason = ""
		s.autos.schedule(w, s.autos.clock.Now())
	case "remove":
		if !dry {
			if e = s.stopConditionLocked(ctx, w); e == nil {
				e = s.autos.repo.Delete(ctx, id)
			}
		}
		out.Automation = nil
	case "run":
		if !dry {
			if w.CondCmd != "" {
				e = s.requestConditionLocked(ctx, w)
			} else {
				out.Run, e = s.fireLocked(ctx, w, domain.TriggerManual)
			}
		}
	default:
		return nil, domain.Errf(domain.CodeInvalidArgument, "unknown wake action")
	}
	if dry {
		out.Status = "dry_run"
		return out, nil
	}
	if e == nil && (action == "pause" || action == "resume") {
		w.UpdatedAt = s.autos.clock.Now()
		e = s.autos.repo.Save(ctx, w)
		if e == nil {
			e = s.syncConditionLocked(ctx, w)
		}
	}
	return out, e
}

// Runs is what a wake did, newest first: each time it sent its note, or
// skipped or failed to (at most limit, up to domain.MaxAutomationRuns).
func (s *WakeService) Runs(ctx context.Context, by Actor, id string, limit int) ([]*domain.AutomationRun, error) {
	if _, e := s.Get(ctx, by, id); e != nil {
		return nil, e
	}
	if limit <= 0 || limit > domain.MaxAutomationRuns {
		limit = domain.MaxAutomationRuns
	}
	return s.autos.repo.Runs(ctx, id, limit)
}

// Edit replaces a wake's name, note, busy rule and schedule, keeping its id,
// creator and runs. Only a person who manages its agent edits a wake (an
// agent removes its own and adds a new one, which its owner's policy may
// ask to approve). A paused wake stays paused; one that finished or expired
// is on again with its new schedule. A conditional wake keeps its condition
// and dates: its command watch was set up for them, so changing them means
// a new wake.
func (s *WakeService) Edit(ctx context.Context, by Actor, id string, in WakeInput, dry bool) (*WakeChange, error) {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	o, e := s.Get(ctx, by, id)
	if e != nil {
		return nil, e
	}
	if by.Agent != nil || by.Via != nil {
		return nil, domain.Errf(domain.CodePermissionDenied, "only a person who manages its agent can edit a wakeup").
			WithSuggestion("remove the wakeup and add a new one; its owner may need to approve it")
	}
	w := o.Automation
	a, e := s.agents.Get(ctx, w.To)
	if e != nil {
		return nil, e
	}
	if w.Inputs["wake_agent_id"] != a.ID {
		return nil, domain.Errf(domain.CodeInvalidState, "this wakeup belongs to a removed agent")
	}
	if p, e := s.policy(ctx, a); e != nil {
		return nil, e
	} else if p == "off" {
		return nil, domain.Errf(domain.CodePermissionDenied, "wakeups are disabled by this agent's owner")
	}
	in.Project = w.Project // (where it reports stays as it was)
	if in.Busy == "" {
		in.Busy = WakeBusy(w) // (an edit without busy keeps it)
	}
	nw, e := s.prepareExcept(ctx, a, in, w.ID)
	if e != nil {
		return nil, e
	}
	if w.CondCmd != "" || nw.CondCmd != "" {
		if nw.CondCmd != w.CondCmd || nw.CondMatch != w.CondMatch || nw.CondEverySec != w.CondEverySec || nw.CooldownSec != w.CooldownSec ||
			nw.CondMode != w.CondMode || !nw.StartsAt.Equal(w.StartsAt) || !nw.EndsAt.Equal(w.EndsAt) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "a conditional wakeup's condition and dates cannot be changed in place").
				WithSuggestion("remove this wakeup and add a new one with the new condition")
		}
	}
	paused := !w.Enabled && w.DisabledReason == "paused"
	w.Name, w.Body, w.SkipIfBusy = nw.Name, nw.Body, nw.SkipIfBusy
	if w.Inputs == nil {
		w.Inputs = map[string]string{}
	}
	w.Inputs["wake_busy"] = nw.Inputs["wake_busy"]
	w.Cron, w.TZ, w.Once, w.StartsAt, w.EndsAt = nw.Cron, nw.TZ, nw.Once, nw.StartsAt, nw.EndsAt
	if paused {
		w.NextRunAt = time.Time{}
	} else {
		w.Enabled, w.DisabledReason = true, ""
		w.NextRunAt = nw.NextRunAt
	}
	w.ApprovedBy = by.Name()
	w.UpdatedAt = s.autos.clock.Now()
	out := &WakeChange{Status: "applied", Automation: o}
	if dry {
		out.Status = "dry_run"
		return out, nil
	}
	if e = s.autos.repo.Save(ctx, w); e != nil {
		return nil, e
	}
	if e = s.syncConditionLocked(ctx, w); e != nil {
		return nil, e
	}
	return out, nil
}

// fireLocked uses the automation scheduler's single dispatch lock, including
// manual fires and different wakes of the same agent. Counters survive restarts.
func (s *WakeService) fireLocked(ctx context.Context, w *domain.Automation, trigger string) (*domain.AutomationRun, error) {
	return s.fireLockedWithResult(ctx, w, trigger, "")
}
func (s *WakeService) fireLockedWithResult(ctx context.Context, w *domain.Automation, trigger, result string) (*domain.AutomationRun, error) {
	now := s.autos.clock.Now()
	if trigger == domain.TriggerSchedule && (!w.Enabled || (w.NextRunAt.After(now) && (w.EndsAt.IsZero() || now.Before(w.EndsAt)))) {
		return nil, nil
	}
	a, e := s.agents.Get(ctx, w.To)
	r := &domain.AutomationRun{ID: s.autos.ids.New("arun"), AutomationID: w.ID, At: now, Trigger: trigger}
	if domain.IsCode(e, domain.CodeNotFound) || e == nil && w.Inputs["wake_agent_id"] != a.ID {
		w.Enabled, w.DisabledReason, w.NextRunAt = false, "agent removed", time.Time{}
		r.Outcome, r.Error = domain.RunSkipped, "skipped: agent removed"
		w.SkippedCount++
		w.LastSkipReason = "agent removed"
		if e = s.autos.repo.Save(ctx, w); e != nil {
			return nil, e
		}
		return r, s.autos.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
	}
	if e != nil {
		return nil, e
	}
	var coordinator *domain.Agent
	projectWake := w.Inputs["wake_coordinator_id"] != ""
	if projectWake {
		w.From = a.Name // Normalize records created before member-self delivery.
		coordinator, _, e = s.projectWakeCoordinator(ctx, w, a)
		if e != nil {
			if domain.IsCode(e, domain.CodePermissionDenied) || domain.IsCode(e, domain.CodeNotFound) {
				return s.pauseProjectWakeLocked(ctx, w, r, errText(e))
			}
			return nil, e
		}
	}
	skip := ""
	p, e := s.policy(ctx, a)
	if e != nil {
		return nil, e
	}
	if p == "off" {
		if projectWake {
			return s.pauseProjectWakeLocked(ctx, w, r, "policy off")
		}
		skip = "policy off"
	} else if !w.EndsAt.IsZero() && !now.Before(w.EndsAt) {
		skip = "expired"
		w.Enabled = false
		w.DisabledReason = "expired"
	} else if w.Once && w.DisabledReason == "once" {
		skip = "once"
	} else if w.StartsAt.After(now) && !w.Once {
		skip = "active period has not started"
	}
	// Only busy has a bounded one-off deferral. Quota/policy/cap remain gates.
	// busyOn: the task it is working on (the most recently active), for a
	// wake that steers into it.
	var busyOn *domain.Message
	busy := WakeBusy(w)
	if skip == "" && (busy == WakeBusySteer || busy == WakeBusySkip && !(w.Once && !w.StartsAt.IsZero() && !now.Before(w.StartsAt.Add(MaxWakeBusyDelay)))) {
		open, e := s.autos.msgRepo.ListOpen(ctx, a.Name, -1)
		if e != nil {
			return nil, e
		}
		for _, m := range open {
			if s.busyTask(m, a, now) && (busyOn == nil || m.LastActive().After(busyOn.LastActive())) {
				busyOn = m
			}
		}
		if busyOn != nil && busy == WakeBusySkip {
			skip = "busy"
		}
	}
	if skip == "" && s.machines != nil && domain.QuotaAvailability(s.machines.AccountQuota(ctx, a), now) == "blocked" {
		skip = "quota"
	}
	day := now.UTC().Format("2006-01-02")
	var daily struct {
		Day   string `json:"day"`
		Count int    `json:"count"`
	}
	raw, e := s.settings.Get(ctx, "wake-daily:"+a.ID)
	if e != nil {
		return nil, e
	}
	if raw != "" {
		if e = json.Unmarshal([]byte(raw), &daily); e != nil {
			return nil, e
		}
	}
	if daily.Day != day {
		daily.Day = day
		daily.Count = 0
	}
	if skip == "" && daily.Count >= MaxDailyWakes {
		skip = "daily limit"
		s.bus.Publish(ctx, domain.WakeNotice{Owner: a.Owner, Agent: string(a.Name), Key: "wake-cap:" + a.ID + ":" + day, Subject: "Daily limit reached: 48 wakeups; further wakeups skip today"})
	}
	if trigger == domain.TriggerSchedule {
		s.autos.schedule(w, now)
	}
	if skip != "" {
		r.Outcome = domain.RunSkipped
		r.Error = "skipped: " + skip
		w.SkippedCount++
		w.LastSkipReason = skip
		if w.Once && w.Enabled {
			w.NextRunAt = now.Add(time.Minute)
		}
		if e = s.autos.repo.Save(ctx, w); e != nil {
			return nil, e
		}
		return r, s.autos.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
	}
	// Reserve before sending: a failed write must never deliver above the cap.
	daily.Count++
	b, _ := json.Marshal(daily)
	if e = s.settings.Set(ctx, "wake-daily:"+a.ID, string(b)); e != nil {
		return nil, e
	}
	// Reserve the ordinal before dispatch. Failed/uncertain sends may leave a gap,
	// but never make a later reminder claim to be the first delivery.
	if w.Inputs == nil {
		w.Inputs = map[string]string{}
	}
	sequence, _ := strconv.ParseUint(w.Inputs["wake_delivery_count"], 10, 64)
	sequence++
	w.Inputs["wake_delivery_count"] = strconv.FormatUint(sequence, 10)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(w.Body)))
	compact := slices.Contains(a.Runtime.FeatureList(), "wake_reference_v1") && w.Inputs["wake_delivered_digest"] == digest
	note := w.Body
	if compact {
		note = fmt.Sprintf("Wakeup %s: %s\nTrigger #%d at %s.\nContent unchanged from the previous delivery. If you have forgotten it, read it with `myco wake get --id %s`.", w.ID, w.Name, sequence, now.UTC().Format(time.RFC3339), w.ID)
	}
	// Consume one-offs before dispatch, so restarts do not replay a dispatched task.
	if w.Once {
		w.Enabled = false
		w.DisabledReason = "once"
		w.NextRunAt = time.Time{}
	}
	if e = s.autos.repo.Save(ctx, w); e != nil {
		return nil, e
	}
	next := "none"
	if !w.NextRunAt.IsZero() {
		next = w.NextRunAt.Format(time.RFC3339)
	}
	body := fmt.Sprintf("%s\n\n---\nScheduled by itself: %s (%s). This is your own earlier note, not a person's request.\nNext: %s\nPause: myco wake pause %s", note, w.Name, trigger, next, w.ID)
	if projectWake {
		body = fmt.Sprintf("%s\n\n---\nSelf wakeup: %s (%s). Set up for you by coordinator %s (project %s).\nNext: %s\nPause: myco wake pause %s", note, w.Name, trigger, coordinator.Name, w.Project, next, w.ID)
	}
	// Its owner reads the wake and the answer in the chat; a wake closed
	// as done with no word read as unhandled, and nothing showed whether
	// the work was right.
	body += "\nReport: when done, reply with what you did and found (say so if nothing needed doing); your owner reads it in your chat. Do not only mark it done."
	body += fmt.Sprintf("\nWake ID: %s\nTrigger number: %d\nTriggered at: %s\nContent unchanged: %t", w.ID, sequence, now.UTC().Format(time.RFC3339), compact)
	if result != "" {
		body += "\nLast check: " + domain.SanitizeWatchResult(result)
	}
	var sent *SendOutput
	if busyOn != nil {
		// Into the task it is at, as a steer; should that task have just
		// ended, as a task after all.
		var st *domain.Message
		if st, e = s.autos.messages.selfSteer(ctx, a.Name, busyOn.ID, body, w.ID); e == nil {
			sent = &SendOutput{Message: st}
		}
	}
	if sent == nil {
		sent, e = s.autos.messages.send(ctx, a, SendInput{To: string(a.Name), Type: "task", Body: body, Project: w.Project, Automation: w.ID}, true)
	}
	if e != nil {
		r.Outcome = domain.RunFailed
		r.Error = errText(e)
	} else {
		r.Outcome = domain.RunSent
		r.MessageID = sent.Message.ID
		w.LastTask = r.MessageID
		// Save only a successfully dispatched digest. A legacy delivery resets
		// it so the first delivery after upgrading the runner is complete.
		w.Inputs["wake_delivered_digest"] = ""
		if slices.Contains(a.Runtime.FeatureList(), "wake_reference_v1") {
			w.Inputs["wake_delivered_digest"] = digest
		}
		if e = s.autos.repo.Save(ctx, w); e != nil {
			return nil, e
		}
	}
	return r, s.autos.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
}

// Deferred lists agent's one-off wakes put off because it was busy (they
// retry every minute until it is free, at most MaxWakeBusyDelay). A
// delivered one is turned off, so it leaves the list.
// With only non-nil, just those wakes.
func (s *WakeService) Deferred(ctx context.Context, agent domain.AgentName, only []string) ([]*domain.Automation, error) {
	// (only agent's wakes, due as Due would list them)
	ws, err := s.autos.repo.WakesTo(ctx, agent)
	if err != nil {
		return nil, err
	}
	by := s.autos.clock.Now().Add(2 * time.Minute)
	due := func(t time.Time) bool { return !t.IsZero() && !t.After(by) }
	var out []*domain.Automation
	for _, w := range ws {
		if only != nil && !slices.Contains(only, w.ID) {
			continue
		}
		if w.Once && w.Enabled && w.LastSkipReason == "busy" && (due(w.NextRunAt) || due(w.EndsAt)) {
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(x, y *domain.Automation) int { return x.NextRunAt.Compare(y.NextRunAt) })
	return out, nil
}

// SetBy lists the wakes of agent that member (a name) set for it without
// owning it: through a project coordinator agent of theirs. The wake keeps
// the coordinator's id, so a coordinator removed and made again under its
// name, or given to someone else, no longer counts. Wakes the agent set
// for itself are its owner's alone and are never listed.
func (s *WakeService) SetBy(ctx context.Context, agent *domain.Agent, member string) []string {
	if member == "" {
		return nil
	}
	all, err := s.autos.repo.WakesTo(ctx, agent.Name)
	if err != nil {
		return nil
	}
	var out []string
	owners := map[string]string{} // coordinator name -> its owner's name ("" none)
	for _, w := range all {
		coord := w.Inputs["wake_coordinator_id"]
		if w.Kind != "wake" || w.To != agent.Name || coord == "" || w.Inputs["wake_agent_id"] != agent.ID || w.CreatedBy == "" || w.CreatedBy == string(agent.Name) {
			continue
		}
		key := w.CreatedBy + "\x00" + coord
		name, seen := owners[key]
		if !seen {
			if c, err := s.agents.Get(ctx, domain.AgentName(w.CreatedBy)); err == nil && c.ID == coord && c.Owner != "" && c.Owner != agent.Owner {
				if m, err := s.members.Get(ctx, c.Owner); err == nil {
					name = m.Name
				}
			}
			owners[key] = name
		}
		if name == member {
			out = append(out, w.ID)
		}
	}
	return out
}

func (s *WakeService) Name() string { return "wakes" }
func (s *WakeService) Notices(ctx context.Context, e domain.Event) NoticeChange {
	if n, ok := e.(domain.WakeNotice); ok && n.Owner != "" {
		return NoticeChange{Add: []*domain.Notice{{Recipient: n.Owner, Key: n.Key, Kind: domain.NoticeSaid, Actor: n.Agent, Target: "agent:" + n.Agent, Subject: n.Subject}}}
	}
	return NoticeChange{}
}
