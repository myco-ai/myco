package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// Coordinator heartbeats (docs/coordinator-card.md): while a project
// coordinator has unfinished tasks or questions waiting in a project, and
// nothing woke it for the project's interval, the Hub sends it one task
// from itself asking it to read its state card, chase what is late and move
// work to free members. Without open items it is never woken.
const (
	DefaultHeartbeatEvery = 45 * time.Minute
	MinHeartbeatEvery     = 10 * time.Minute
	MaxHeartbeatEvery     = 24 * time.Hour
	// CardDoneWindow is how far back a card lists finished tasks.
	CardDoneWindow = 24 * time.Hour
	// cardMaxText caps a card's text, in bytes.
	cardMaxText = 3500
)

func heartbeatEveryKey(projectID string) string { return "coord-heartbeat-every:" + projectID }
func heartbeatStateKey(projectID, agentID string) string {
	return "coord-heartbeat:" + projectID + ":" + agentID
}

// heartbeatState is the last heartbeat sent to a coordinator in a project.
type heartbeatState struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// SetCoordinator gives the monitor what state cards and heartbeats need.
func (s *TaskMonitorService) SetCoordinator(agents domain.AgentRepository, settings domain.SettingRepository, wakes *WakeService) {
	s.agents, s.settings, s.wakes = agents, settings, wakes
}

// SetExpectation keeps when a task's sender expects it finished and
// returns that time (also on a dry run, which keeps nothing).
func (s *TaskMonitorService) SetExpectation(ctx context.Context, m *domain.Message, d time.Duration, dry bool) (time.Time, error) {
	at := m.CreatedAt.Add(d).UTC()
	if dry {
		return at, nil
	}
	return at, s.repo.SetTaskExpectation(ctx, m.ID, at)
}

// HeartbeatEvery is a project's heartbeat interval (0: off) and whether
// it is the default.
func (s *TaskMonitorService) HeartbeatEvery(ctx context.Context, projectID string) (time.Duration, bool, error) {
	if s.settings == nil {
		return 0, false, nil
	}
	raw, err := s.settings.Get(ctx, heartbeatEveryKey(projectID))
	if err != nil {
		return 0, false, err
	}
	if raw == "" {
		return DefaultHeartbeatEvery, true, nil
	}
	var sec int
	if _, err := fmt.Sscan(raw, &sec); err != nil || sec < 0 {
		return DefaultHeartbeatEvery, true, nil
	}
	return time.Duration(sec) * time.Second, false, nil
}

// HeartbeatPolicy shows or sets (set non-nil; 0 turns it off) a project's
// heartbeat interval: its coordinators and owner only, as alert settings.
func (s *TaskMonitorService) HeartbeatPolicy(ctx context.Context, by Actor, name string, set *time.Duration, dry bool) (api.CoordinatorHeartbeat, error) {
	if s.settings == nil {
		return api.CoordinatorHeartbeat{}, domain.Errf(domain.CodeUnsupported, "coordinator heartbeats are not enabled on this Hub").WithSuggestion("upgrade the workspace Hub")
	}
	p, err := s.project(ctx, by, name, true)
	if err != nil {
		return api.CoordinatorHeartbeat{}, err
	}
	every, def, err := s.HeartbeatEvery(ctx, p.Project.ID)
	if err != nil {
		return api.CoordinatorHeartbeat{}, err
	}
	if set != nil {
		if *set != 0 && (*set < MinHeartbeatEvery || *set > MaxHeartbeatEvery || *set%time.Second != 0) {
			return api.CoordinatorHeartbeat{}, domain.Errf(domain.CodeInvalidArgument, "heartbeat interval must be from 10m to 24h, or off").WithSuggestion("use --every 45m, or --off")
		}
		every, def = *set, false
		if !dry {
			if err := s.settings.Set(ctx, heartbeatEveryKey(p.Project.ID), fmt.Sprint(int(every/time.Second))); err != nil {
				return api.CoordinatorHeartbeat{}, err
			}
		}
	}
	return api.CoordinatorHeartbeat{Project: p.Project.Name, EverySec: int(every / time.Second), Default: def}, nil
}

// Coordinated are the active projects a coordinates, by name.
func (s *TaskMonitorService) Coordinated(ctx context.Context, a *domain.Agent) ([]string, error) {
	if s.projects == nil {
		return nil, domain.Errf(domain.CodeUnsupported, "projects are unavailable").WithSuggestion("upgrade the workspace Hub")
	}
	ms, byID, err := s.projects.Of(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range ms {
		p := byID[m.Project]
		if m.Role == domain.ProjectRoleCoordinator && p != nil && !p.Archived {
			out = append(out, p.Name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// CardInput is what a state card is built from; the roster comes from the
// HTTP layer, which knows the caller's quota visibility.
type CardInput struct {
	Coordinator domain.AgentName
	Project     string
	Goal        string
	// Tasks are the project's open tasks (any sender).
	Tasks       []domain.TaskRecord
	Closed      []domain.TaskRecord
	ClosedTotal int
	Members     []api.RosterMember
	Heartbeat   time.Duration
	Now         time.Time
}

// CardInput loads a's card for project, which it must coordinate.
func (s *TaskMonitorService) CardInput(ctx context.Context, a *domain.Agent, project string) (CardInput, error) {
	in := CardInput{Coordinator: a.Name, Now: s.clock.Now()}
	if s.projects == nil {
		return in, domain.Errf(domain.CodeUnsupported, "projects are unavailable").WithSuggestion("upgrade the workspace Hub")
	}
	v, ok, err := s.projects.Coordinates(ctx, a, project)
	if err != nil {
		return in, err
	}
	if !ok {
		return in, domain.Errf(domain.CodePermissionDenied, "%s does not coordinate project %s", a.Name, project).WithSuggestion("only a project's coordinators have a state card; see myco task board")
	}
	in.Project, in.Goal = v.Project.Name, v.Project.Goal
	if in.Tasks, err = s.repo.ListTasks(ctx, domain.TaskFilter{Project: v.Project.Name}); err != nil {
		return in, err
	}
	if in.Closed, in.ClosedTotal, err = s.repo.ClosedTasks(ctx, a.Name, v.Project.Name, in.Now.Add(-CardDoneWindow), api.CardMaxDone); err != nil {
		return in, err
	}
	if in.Heartbeat, _, err = s.HeartbeatEvery(ctx, v.Project.ID); err != nil {
		return in, err
	}
	return in, nil
}

// BuildCoordinatorCard is the card for in, with its text.
func BuildCoordinatorCard(in CardInput) api.CoordinatorCard {
	now := in.Now
	c := api.CoordinatorCard{Project: in.Project, GeneratedAt: now, Goal: in.Goal, Open: []api.CardTask{}, Decisions: []api.CardDecision{},
		Free: []api.CardMember{}, Busy: []api.CardMember{}, Done: []api.CardTask{}, HeartbeatEverySec: int(in.Heartbeat / time.Second)}
	me := in.Coordinator
	var open []domain.TaskRecord
	for _, t := range in.Tasks {
		if t.Project != in.Project {
			continue
		}
		if t.Asking != "" && (t.Sender == me || t.Recipient == me) && t.Sender != t.Recipient {
			since := t.AskingSince
			if since.IsZero() {
				since = t.UpdatedAt
			}
			c.Decisions = append(c.Decisions, api.CardDecision{TaskID: t.ID, From: string(t.Sender), To: string(t.Recipient), WaitingOn: string(t.Sender), Since: since, WaitSec: cardSecs(now.Sub(since))})
		}
		if t.Sender == me && t.Recipient != me {
			open = append(open, t)
		}
	}
	stale := func(t domain.TaskRecord) bool { return !now.Before(t.LastActivity().Add(t.StaleAfter)) }
	sort.SliceStable(open, func(i, j int) bool {
		a, b := open[i], open[j]
		if a.Overdue(now) != b.Overdue(now) {
			return a.Overdue(now)
		}
		if stale(a) != stale(b) {
			return stale(a)
		}
		return a.CreatedAt.Before(b.CreatedAt)
	})
	c.OpenTotal = len(open)
	for _, t := range open {
		row := cardTask(t, now)
		row.Stale = stale(t)
		if row.Overdue {
			c.Overdue++
		}
		if row.Stale {
			c.Stale++
		}
		if len(c.Open) < api.CardMaxOpen {
			c.Open = append(c.Open, row)
		}
	}
	sort.SliceStable(c.Decisions, func(i, j int) bool { return c.Decisions[i].Since.Before(c.Decisions[j].Since) })
	decisions := len(c.Decisions)
	if decisions > api.CardMaxDecisions {
		c.Decisions = c.Decisions[:api.CardMaxDecisions]
	}
	for _, m := range in.Members {
		if m.Name == string(me) || m.Kind != domain.KindAgent || m.External {
			continue
		}
		row := api.CardMember{Name: m.Name, State: m.State, Queued: m.Queued, InProgress: m.InProgress, Quota: m.Quota.Availability, Remaining: m.Quota.Remaining}
		switch {
		case !m.Online || m.Away != "" || m.Quota.Availability == "blocked":
			c.Unavailable++
		case m.Queued+m.InProgress == 0:
			c.Free = append(c.Free, row)
		default:
			c.Busy = append(c.Busy, row)
		}
	}
	// Known room first, then the most room.
	sort.SliceStable(c.Free, func(i, j int) bool { return cardQuotaRank(c.Free[i]) > cardQuotaRank(c.Free[j]) })
	sort.SliceStable(c.Busy, func(i, j int) bool {
		return c.Busy[i].Queued+c.Busy[i].InProgress > c.Busy[j].Queued+c.Busy[j].InProgress
	})
	c.DoneTotal = in.ClosedTotal
	for _, t := range in.Closed {
		if len(c.Done) >= api.CardMaxDone {
			break
		}
		row := cardTask(t, now)
		row.Overdue = false
		closed := t.UpdatedAt
		row.ClosedAt = &closed
		c.Done = append(c.Done, row)
	}
	c.Text = cardText(c, decisions, string(me))
	return c
}

func cardTask(t domain.TaskRecord, now time.Time) api.CardTask {
	row := api.CardTask{ID: t.ID, To: string(t.Recipient), Status: string(t.Status), SentAt: t.CreatedAt, AgeSec: cardSecs(now.Sub(t.CreatedAt))}
	if !t.ExpectAt.IsZero() {
		at := t.ExpectAt
		row.ExpectAt = &at
		row.Overdue = t.Overdue(now)
	}
	if t.Asking != "" {
		row.Status = string(domain.CountAsking)
	}
	return row
}

func cardQuotaRank(m api.CardMember) float64 {
	switch {
	case m.Quota == "available" && m.Remaining != nil:
		return 1 + *m.Remaining
	case m.Quota == "available":
		return 1
	}
	return 0
}

func cardSecs(d time.Duration) int64 {
	if d < 0 {
		return 0
	}
	return int64(d / time.Second)
}

// short prints a duration in minutes, hours or days.
func cardDur(d time.Duration) string {
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func cardMemberText(m api.CardMember, busy bool) string {
	q := "quota " + m.Quota
	if m.Remaining != nil {
		q = fmt.Sprintf("quota %d%% left", int(*m.Remaining*100+0.5))
	}
	if busy {
		return fmt.Sprintf("%s (%d queued, %d at work; %s)", m.Name, m.Queued, m.InProgress, q)
	}
	return fmt.Sprintf("%s (%s)", m.Name, q)
}

// cardText is the card as a coordinator reads it at the top of a wake.
func cardText(c api.CoordinatorCard, decisions int, me string) string {
	var b strings.Builder
	now := c.GeneratedAt
	fmt.Fprintf(&b, "--- coordinator state card: project %s (%s) ---\n", c.Project, now.UTC().Format("2006-01-02 15:04 UTC"))
	b.WriteString("Read from the Hub's task board, the one source of truth; your own notes or task list are only a draft.\n")
	if goal := strings.TrimSpace(c.Goal); goal != "" {
		if r := []rune(goal); len(r) > 300 {
			goal = string(r[:300]) + "…"
		}
		fmt.Fprintf(&b, "Goal: %s\n", strings.ReplaceAll(goal, "\n", " "))
	} else {
		fmt.Fprintf(&b, "Goal: (none set; the owner sets it with myco project edit --name %s --goal \"...\")\n", c.Project)
	}
	fmt.Fprintf(&b, "Open tasks you sent: %d", c.OpenTotal)
	if c.Overdue > 0 || c.Stale > 0 {
		fmt.Fprintf(&b, " (%d overdue, %d stale)", c.Overdue, c.Stale)
	}
	b.WriteString("\n")
	for _, t := range c.Open {
		fmt.Fprintf(&b, "- %s → %s: %s, sent %s ago", t.ID, t.To, t.Status, cardDur(time.Duration(t.AgeSec)*time.Second))
		if t.ExpectAt != nil {
			if t.Overdue {
				fmt.Fprintf(&b, ", OVERDUE by %s", cardDur(now.Sub(*t.ExpectAt)))
			} else {
				fmt.Fprintf(&b, ", expected in %s", cardDur(t.ExpectAt.Sub(now)))
			}
		}
		if t.Stale {
			b.WriteString(", STALE (no activity)")
		}
		b.WriteString("\n")
	}
	if c.OpenTotal > len(c.Open) {
		fmt.Fprintf(&b, "- … %d more: myco task board --project %s\n", c.OpenTotal-len(c.Open), c.Project)
	}
	fmt.Fprintf(&b, "Waiting on a decision: %d\n", decisions)
	for _, d := range c.Decisions {
		wait := cardDur(time.Duration(d.WaitSec) * time.Second)
		if d.WaitingOn == me {
			fmt.Fprintf(&b, "- %s: %s asks you; waiting for your answer for %s\n", d.TaskID, d.To, wait)
		} else {
			fmt.Fprintf(&b, "- %s: you asked %s; waiting for their answer for %s\n", d.TaskID, d.WaitingOn, wait)
		}
	}
	if decisions > len(c.Decisions) {
		fmt.Fprintf(&b, "- … %d more\n", decisions-len(c.Decisions))
	}
	b.WriteString("Members (working for this project): ")
	var free []string
	for i, m := range c.Free {
		if i >= api.CardMaxMembers {
			free = append(free, fmt.Sprintf("+%d", len(c.Free)-i))
			break
		}
		free = append(free, cardMemberText(m, false))
	}
	var busy []string
	for i, m := range c.Busy {
		if i >= api.CardMaxMembers {
			busy = append(busy, fmt.Sprintf("+%d", len(c.Busy)-i))
			break
		}
		busy = append(busy, cardMemberText(m, true))
	}
	fmt.Fprintf(&b, "free %d", len(c.Free))
	if len(free) > 0 {
		fmt.Fprintf(&b, ": %s", strings.Join(free, ", "))
	}
	fmt.Fprintf(&b, "; busy %d", len(c.Busy))
	if len(busy) > 0 {
		fmt.Fprintf(&b, ": %s", strings.Join(busy, ", "))
	}
	fmt.Fprintf(&b, "; offline, away or out of quota %d.\n", c.Unavailable)
	fmt.Fprintf(&b, "Finished in the last 24h: %d", c.DoneTotal)
	var done []string
	for _, t := range c.Done {
		at := now
		if t.ClosedAt != nil {
			at = *t.ClosedAt
		}
		done = append(done, fmt.Sprintf("%s → %s %s %s ago", t.ID, t.To, t.Status, cardDur(now.Sub(at))))
	}
	if len(done) > 0 {
		fmt.Fprintf(&b, " (latest: %s)", strings.Join(done, "; "))
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Again: myco coordinator card --project %s. Late work: ask its holder or steer it (myco message steer --id <task>); a queued task moves with myco message reassign --id <task> --to <free member>.\n", c.Project)
	b.WriteString("--- end of state card ---\n")
	s := b.String()
	if len(s) > cardMaxText {
		cut := strings.LastIndex(s[:cardMaxText], "\n")
		if cut < 0 {
			cut = cardMaxText
		}
		s = s[:cut] + "\n… (cut short: myco coordinator card --project " + c.Project + ")\n--- end of state card ---\n"
	}
	return s
}

// heartbeatCandidates are the (project, coordinator) pairs with open items:
// tasks a coordinator sent in its project that are not finished (also those
// whose holder asks it a question). A question the coordinator itself asked
// a person does not count: awake, it could only wait. Its own self-tasks
// (wakeups, heartbeats) do not count either.
func heartbeatCandidates(tasks []domain.TaskRecord, coordinators map[string][]domain.AgentName) map[[2]string]bool {
	out := map[[2]string]bool{}
	for _, t := range tasks {
		if t.Project == "" || t.Sender == t.Recipient {
			continue
		}
		for _, c := range coordinators[t.Project] {
			if c == t.Sender {
				out[[2]string{t.Project, string(c)}] = true
			}
		}
	}
	return out
}

// projectCoordinators lists the coordinators of every project with an open
// task (best effort, as coordinators).
func (s *TaskMonitorService) projectCoordinators(ctx context.Context, tasks []domain.TaskRecord) (map[string][]domain.AgentName, map[string]*domain.Project) {
	out := map[string][]domain.AgentName{}
	byName := map[string]*domain.Project{}
	if s.projects == nil {
		return out, byName
	}
	for _, t := range tasks {
		if t.Project == "" {
			continue
		}
		if _, done := out[t.Project]; done {
			continue
		}
		out[t.Project] = nil
		p, err := s.projects.projects.Get(ctx, t.Project)
		if err != nil || p.Archived {
			continue
		}
		byName[t.Project] = p
		members, err := s.projects.projects.Members(ctx, p.ID)
		if err != nil {
			continue
		}
		for _, m := range members {
			if m.Role == domain.ProjectRoleCoordinator {
				out[t.Project] = append(out[t.Project], m.Agent)
			}
		}
	}
	return out, byName
}

// heartbeats sends the heartbeats due now (called from Tick with the open
// tasks it read). Errors on one coordinator do not stop the others.
func (s *TaskMonitorService) heartbeats(ctx context.Context, tasks []domain.TaskRecord, now time.Time) {
	if s.agents == nil || s.settings == nil || s.messages == nil {
		return
	}
	coordinators, projects := s.projectCoordinators(ctx, tasks)
	cands := heartbeatCandidates(tasks, coordinators)
	keys := make([][2]string, 0, len(cands))
	for k := range cands {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+"\x00"+keys[i][1] < keys[j][0]+"\x00"+keys[j][1] })
	for _, k := range keys {
		p := projects[k[0]]
		if p == nil {
			continue
		}
		if err := s.heartbeat(ctx, p, domain.AgentName(k[1]), now); err != nil && ctx.Err() == nil {
			s.logHeartbeat(p.Name, k[1], err)
		}
	}
}

func (s *TaskMonitorService) logHeartbeat(project, agent string, err error) {
	slog.Warn("coordinator heartbeat failed", "project", project, "agent", agent, "err", err)
}

func (s *TaskMonitorService) heartbeat(ctx context.Context, p *domain.Project, name domain.AgentName, now time.Time) error {
	every, _, err := s.HeartbeatEvery(ctx, p.ID)
	if err != nil || every <= 0 {
		return err
	}
	a, err := s.agents.Get(ctx, name)
	if err != nil {
		return err
	}
	if a.Kind() != domain.KindAgent || !remindsAgent(a.Binding.Harness) {
		return nil
	}
	key := heartbeatStateKey(p.ID, a.ID)
	var st heartbeatState
	if raw, err := s.settings.Get(ctx, key); err != nil {
		return err
	} else if raw != "" {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	// One heartbeat at a time: the last one must be finished first.
	if st.Message != "" {
		if m, err := s.messages.messages.Get(ctx, st.Message); err == nil && !m.Status.Terminal() {
			return nil
		}
	}
	last := st.At
	if got, err := s.repo.LastReceived(ctx, a.Name); err != nil {
		return err
	} else if got.After(last) {
		last = got
	}
	if now.Before(last.Add(every)) {
		return nil
	}
	if s.wakes != nil {
		if pol, err := s.wakes.policy(ctx, a); err != nil || pol == "off" {
			return err
		}
		if s.wakes.machines != nil && domain.QuotaAvailability(s.wakes.machines.AccountQuota(ctx, a), now) == "blocked" {
			return nil
		}
	}
	out, err := s.messages.send(ctx, a, SendInput{To: string(a.Name), Type: string(domain.TypeTask), Body: HeartbeatBody(p.Name, every), Project: p.Name, Automation: domain.HeartbeatAutomation}, true)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(heartbeatState{At: now, Message: out.Message.ID})
	return s.settings.Set(ctx, key, string(b))
}

// HeartbeatBody is the heartbeat task: the three things to do this turn.
func HeartbeatBody(project string, every time.Duration) string {
	return fmt.Sprintf(`Coordinator heartbeat for project %[1]s: you have unfinished tasks or questions waiting there, and nothing woke you for %[2]s.
This turn, do only these three things:
1. Read the state card (above this message; if it is not there: myco coordinator card --project %[1]s).
2. Chase what is overdue or stale: ask its holder where it stands (myco message send --to <member> --project %[1]s --body "<question>") or steer it (myco message steer --id <task> --body "<update>").
3. Move work from busy or unavailable members to free ones: myco message reassign --id <task> --to <free member> for a task still queued; otherwise send it to the free member and tell the old holder to stop.
Do not start new work in this turn. Then reply in a line or two with what you did (say so if nothing needed doing).
---
Heartbeat: every %[2]s while you have open tasks or questions in this project. The owner or a coordinator changes it: myco coordinator heartbeat set --project %[1]s --every 1h (or --off).`, project, cardDur(every))
}
