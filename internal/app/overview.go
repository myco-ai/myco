package app

import (
	"context"
	"sort"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// AgentState summarizes what an agent is doing right now.
type AgentState string

const (
	StateWorking AgentState = "working" // has acked messages that show life
	StatePending AgentState = "pending" // has queued, delivered, or held messages
	StateIdle    AgentState = "idle"    // online, nothing to do
	StateOffline AgentState = "offline" // not seen within the online window
)

// AgentOverview is one agent with its live counters.
type AgentOverview struct {
	Agent  *domain.Agent
	State  AgentState
	Online bool
	Queued int
	// InProgress counts acked messages that show life: the agent is online
	// and one of them was worked on lately (see staleAfter).
	InProgress int
	// Stale counts accepted tasks without current work: the agent is away,
	// activity is old, or its session returned to inbox wait after the last
	// task activity. They stay open but do not make the agent working.
	Stale    int
	StaleIDs []string
	Held     int
	Watching int
	Goal     *domain.Goal
	// Asking counts held tasks waiting on a question to their sender (they
	// are in Held too).
	Asking int
	// Current lists open messages; only filled when the viewer may see them
	// (admin, or the agent itself).
	Current []*domain.Message
}

// Overview is the network snapshot for dashboards.
type Overview struct {
	GeneratedAt time.Time
	Agents      []AgentOverview
	// Recent messages: all (admin) or those involving the viewer.
	Recent []*domain.Message
}

// OverviewService builds dashboard snapshots.
type OverviewService struct {
	goals   domain.GoalRepository
	watches domain.WatchRepository

	agents       domain.AgentRepository
	messages     domain.MessageRepository
	clock        Clock
	onlineWindow time.Duration
	presence     *Presence
	taskActivity func(string) time.Time // latest task-specific transport activity before its throttled persistence
}

// How long an acked task may go without a sign of life before it no
// longer counts as being worked on. A runner reads its task every few
// seconds while it runs; a session shows life when it reports progress,
// reads the task or uploads its trace, which can be far apart.
const (
	StaleRunner  = 5 * time.Minute
	StaleSession = 30 * time.Minute
)

// SetPresence lets the overview tell runners (quick to show life) from
// sessions.
func (s *OverviewService) SetPresence(p *Presence) { s.presence = p }

func (s *OverviewService) staleAfter(a *domain.Agent) time.Duration {
	if s.presence != nil {
		if r, _ := s.presence.State(a.Name, s.onlineWindow); r == ReceivingRunner {
			return StaleRunner
		}
	}
	return StaleSession
}

// SetTaskActivity supplies the latest task-specific activity while durable
// writes are throttled. Wire it before serving requests; presence/heartbeats
// must never supply this timestamp.
func (s *OverviewService) SetTaskActivity(read func(string) time.Time) { s.taskActivity = read }

// NewOverviewService wires the overview use case.
func NewOverviewService(agents domain.AgentRepository, messages domain.MessageRepository, clock Clock, onlineWindow time.Duration) *OverviewService {
	return &OverviewService{agents: agents, messages: messages, clock: clock, onlineWindow: onlineWindow}
}

func (s *OverviewService) SetGoals(g domain.GoalRepository) { s.goals = g }
func (s *OverviewService) goalMap(ctx context.Context) (map[string]*domain.Goal, error) {
	out := map[string]*domain.Goal{}
	if s.goals == nil {
		return out, nil
	}
	rs, e := s.goals.List(ctx, true)
	if e != nil {
		return nil, e
	}
	for _, r := range rs {
		g := r.Goal
		out[g.Agent] = &g
	}
	return out, nil
}
func (s *OverviewService) SetWatches(w domain.WatchRepository) { s.watches = w }
func (s *OverviewService) watchCounts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	if s.watches == nil {
		return out, nil
	}
	ws, err := s.watches.List(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		out[w.Agent]++
	}
	return out, nil
}

// State returns one agent's live state, keeping the all-agent fallback for
// repository adapters that do not implement recipient-scoped state reads.
func (s *OverviewService) State(ctx context.Context, name domain.AgentName) (AgentOverview, error) {
	reader, ok := s.messages.(domain.RecipientStateReader)
	if !ok {
		states, err := s.States(ctx)
		return states[name], err
	}
	agent, err := s.agents.Get(ctx, name)
	if err != nil {
		return AgentOverview{}, err
	}
	counts, activity, err := reader.OpenStateFor(ctx, name)
	if err != nil {
		return AgentOverview{}, err
	}
	goals, err := s.goalMap(ctx)
	if err != nil {
		return AgentOverview{}, err
	}
	watching, err := s.watchCounts(ctx)
	if err != nil {
		return AgentOverview{}, err
	}
	state := s.stateOf(agent, counts, activity, s.clock.Now())
	state.Goal = goals[string(name)]
	state.Watching = watching[string(name)]
	return state, nil
}

// States returns every agent's live state and counters, without message
// contents (for agent listings).
func (s *OverviewService) States(ctx context.Context) (map[domain.AgentName]AgentOverview, error) {
	agents, err := s.agents.List(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.messages.OpenCounts(ctx)
	if err != nil {
		return nil, err
	}
	acts, err := s.messages.AckedActivity(ctx)
	if err != nil {
		return nil, err
	}
	goals, err := s.goalMap(ctx)
	if err != nil {
		return nil, err
	}
	watching, err := s.watchCounts(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := make(map[domain.AgentName]AgentOverview, len(agents))
	for _, a := range agents {
		v := s.stateOf(a, counts[a.Name], acts[a.Name], now)
		v.Watching = watching[string(a.Name)]
		v.Goal = goals[string(a.Name)]
		out[a.Name] = v
	}
	return out, nil
}

func (s *OverviewService) stateOf(a *domain.Agent, c map[domain.Status]int, acts []domain.Activity, now time.Time) AgentOverview {
	o := AgentOverview{
		Agent: a, Online: a.IsOnline(now, s.onlineWindow),
		Queued: c[domain.StatusQueued] + c[domain.StatusDelivered], Held: c[domain.StatusHeld] + c[domain.CountAsking],
		Asking: c[domain.CountAsking],
		Stale:  c[domain.StatusAcked], // accepted counts alone do not prove current work
	}
	if len(acts) > 0 {
		limit := s.staleAfter(a)
		o.InProgress = 0
		waitOpen, waitSince, _ := s.presence.Wait(a.Name)
		for _, t := range acts {
			at := t.At
			if s.taskActivity != nil {
				if fresh := s.taskActivity(t.ID); fresh.After(at) {
					at = fresh
				}
			}
			// Returning to inbox wait is an explicit idle signal for work
			// last touched before that wait. A new task read/progress/trace
			// after it began still proves work, even with a background wait.
			waiting := waitOpen && !at.After(waitSince)
			if o.Online && !waiting && now.Sub(at) < limit {
				o.InProgress++
			} else {
				o.StaleIDs = append(o.StaleIDs, t.ID)
			}
		}
		o.Stale = len(o.StaleIDs)
	}
	switch {
	case o.InProgress > 0:
		o.State = StateWorking
	case o.Queued+o.Held > 0:
		o.State = StatePending
	case o.Online:
		o.State = StateIdle
	default:
		o.State = StateOffline
	}
	return o
}

// Snapshot returns the overview as seen by viewer (nil viewer = admin).
// Non-admin viewers see every agent's profile and counters, but message
// contents only for messages they are part of.
func (s *OverviewService) Snapshot(ctx context.Context, viewer *domain.Agent, recentLimit int) (*Overview, error) {
	agents, err := s.agents.List(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.messages.OpenCounts(ctx)
	if err != nil {
		return nil, err
	}
	acts, err := s.messages.AckedActivity(ctx)
	if err != nil {
		return nil, err
	}
	goals, err := s.goalMap(ctx)
	if err != nil {
		return nil, err
	}
	watching, err := s.watchCounts(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	ov := &Overview{GeneratedAt: now}
	for _, a := range agents {
		o := s.stateOf(a, counts[a.Name], acts[a.Name], now)
		o.Watching = watching[string(a.Name)]
		o.Goal = goals[string(a.Name)]
		if (viewer == nil || viewer.Name == a.Name) && o.InProgress+o.Stale+o.Held+o.Queued > 0 {
			if o.Current, err = s.messages.ListOpen(ctx, a.Name, 10); err != nil {
				return nil, err
			}
		}
		ov.Agents = append(ov.Agents, o)
	}
	order := map[AgentState]int{StateWorking: 0, StatePending: 1, StateIdle: 2, StateOffline: 3}
	sort.SliceStable(ov.Agents, func(i, j int) bool {
		if oi, oj := order[ov.Agents[i].State], order[ov.Agents[j].State]; oi != oj {
			return oi < oj
		}
		return ov.Agents[i].Agent.Name < ov.Agents[j].Agent.Name
	})
	var who domain.AgentName
	if viewer != nil {
		who = viewer.Name
	}
	if ov.Recent, err = s.messages.ListRecent(ctx, who, recentLimit); err != nil {
		return nil, err
	}
	return ov, nil
}
