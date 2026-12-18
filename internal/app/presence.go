package app

import (
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Presence tracks, in memory, how each agent is currently receiving messages.
//
// An agent can receive in two ways: a session keeps `myco inbox wait` running
// (it is "live" and reads its own inbox), or a runner pulls messages and wakes
// the session for each one. While a session is live, runner pulls get nothing,
// so the two never compete; the runner takes over again a grace period after
// the session's last wait ends.
type Presence struct {
	clock Clock
	grace time.Duration // a live session stays live this long after its last wait
	busy  time.Duration // how long a runner's "session in use" report counts

	mu        sync.Mutex
	listeners map[domain.AgentName]*listener
	runner    map[domain.AgentName]time.Time // last runner pull
	inUse     map[domain.AgentName]time.Time // last "session in use" release
	asking    map[domain.AgentName]sessionAsking
}

// sessionAsking is a session blocked on a question to its person in the
// session itself (Claude Code's AskUserQuestion or ExitPlanMode), as its
// hook reported.
type sessionAsking struct {
	tool  string
	since time.Time
}

type listener struct {
	active int
	last   time.Time
	since  time.Time // start of the current continuous group of overlapping waits
}

// NewPresence returns a tracker; grace is how long a session counts as live
// after its last `inbox wait` returned.
func NewPresence(clock Clock, grace time.Duration) *Presence {
	return &Presence{clock: clock, grace: grace, busy: 5 * time.Minute,
		listeners: map[domain.AgentName]*listener{}, runner: map[domain.AgentName]time.Time{}, inUse: map[domain.AgentName]time.Time{},
		asking: map[domain.AgentName]sessionAsking{}}
}

// Listen marks agent as live until the returned func is called.
func (p *Presence) Listen(agent domain.AgentName) (done func()) {
	p.mu.Lock()
	l := p.listeners[agent]
	if l == nil {
		l = &listener{}
		p.listeners[agent] = l
	}
	if l.active == 0 {
		l.since = p.clock.Now()
	}
	// A session waiting on its inbox is not stuck on a question in it.
	delete(p.asking, agent)
	l.active++
	l.last = p.clock.Now()
	p.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			l.active--
			l.last = p.clock.Now()
			p.mu.Unlock()
		})
	}
}

// Live reports whether a session of agent is receiving through `inbox wait`.
func (p *Presence) Live(agent domain.AgentName) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.liveLocked(agent, p.clock.Now())
}

func (p *Presence) liveLocked(agent domain.AgentName, now time.Time) bool {
	l := p.listeners[agent]
	return l != nil && (l.active > 0 || now.Sub(l.last) < p.grace)
}

// Wait reports whether a session of agent has an `inbox wait` open now,
// and since when (open) or when the last one ended (not open). known is
// false when agent has not waited since the hub started.
func (p *Presence) Wait(agent domain.AgentName) (open bool, at time.Time, known bool) {
	if p == nil {
		return false, time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.listeners[agent]
	if l == nil {
		return false, time.Time{}, false
	}
	if l.active > 0 {
		return true, l.since, true
	}
	return false, l.last, true
}

// SetAsking records that a session of agent waits on a question to its
// person in the session (tool names it: AskUserQuestion, ExitPlanMode),
// or, with tool "", that it no longer does. The time of the first report
// is kept while the same question stays open.
func (p *Presence) SetAsking(agent domain.AgentName, tool string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if tool == "" {
		delete(p.asking, agent)
		return
	}
	if cur, ok := p.asking[agent]; ok && cur.tool == tool {
		return
	}
	p.asking[agent] = sessionAsking{tool: tool, since: p.clock.Now()}
}

// Asking reports the question a session of agent waits on in the session,
// and since when; ok is false when there is none.
func (p *Presence) Asking(agent domain.AgentName) (tool string, since time.Time, ok bool) {
	if p == nil {
		return "", time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	a, ok := p.asking[agent]
	return a.tool, a.since, ok
}

// RunnerPulled records a pull by agent's runner.
func (p *Presence) RunnerPulled(agent domain.AgentName) {
	p.mu.Lock()
	p.runner[agent] = p.clock.Now()
	p.mu.Unlock()
}

// SessionInUse records that agent's runner found its session in use by
// someone else (e.g. open in a terminal) and handed a message back.
func (p *Presence) SessionInUse(agent domain.AgentName) {
	p.mu.Lock()
	p.inUse[agent] = p.clock.Now()
	p.mu.Unlock()
}

// ReceivingSession and ReceivingRunner name how an agent receives messages.
const (
	ReceivingSession = "session"
	ReceivingRunner  = "runner"
)

// State reports how agent receives right now ("session", "runner" or "" when
// nothing has pulled within window) and whether its runner recently found
// the session in use.
func (p *Presence) State(agent domain.AgentName, window time.Duration) (receiving string, inUse bool) {
	if p == nil {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	switch {
	case p.liveLocked(agent, now):
		return ReceivingSession, false
	case !p.runner[agent].IsZero() && now.Sub(p.runner[agent]) <= window:
		receiving = ReceivingRunner
	}
	t := p.inUse[agent]
	return receiving, !t.IsZero() && now.Sub(t) < p.busy
}
