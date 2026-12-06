package app

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// AsideService deliberately has no repository, message service, audit or logger.
// Questions and answers live only until the private owner's HTTP call returns.
type AsideService struct {
	agents    *AgentService
	members   *MemberService
	mu        sync.Mutex
	pending   map[string]*asidePending
	calls     map[string]*asideBudget
	rates     map[string][]time.Time
	budgetNow func() time.Time
	changed   chan struct{}
	timeout   time.Duration
}
type asidePending struct {
	item                   api.Aside
	agentID, owner, runner string
	claimed                bool
	answer                 chan api.AsideAnswer
}
type asideBudget struct {
	owner, agent string
	count        int
	busy         bool
	at           time.Time
}

func NewAsideService(agents *AgentService, members *MemberService) *AsideService {
	return &AsideService{agents: agents, members: members, pending: map[string]*asidePending{}, calls: map[string]*asideBudget{}, rates: map[string][]time.Time{}, budgetNow: time.Now, changed: make(chan struct{}), timeout: 52 * time.Second}
}
func (s *AsideService) notify() { close(s.changed); s.changed = make(chan struct{}) }
func (s *AsideService) Ask(ctx context.Context, actor Actor, name string, in api.AsideRequest) (api.AsideAnswer, error) {
	var empty api.AsideAnswer
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if actor.Agent != nil || actor.Via != nil || (actor.Member != nil && !actor.Member.Active()) {
		return empty, domain.Errf(domain.CodePermissionDenied, "only the agent's human owner may ask an aside")
	}
	owner := actor.MemberID()
	if actor.Admin && actor.Member == nil {
		m, e := s.members.Owner(ctx)
		if e != nil {
			return empty, e
		}
		owner = m.ID
	}
	a, e := s.agents.Get(ctx, name)
	if e != nil {
		return empty, e
	}
	if owner == "" || a.Owner != owner {
		return empty, domain.Errf(domain.CodePermissionDenied, "only the agent's human owner may ask an aside")
	}
	if len(in.CallID) < 8 || len(in.CallID) > 128 || strings.ContainsAny(in.CallID, "\x00\r\n") || strings.TrimSpace(in.Question) == "" || len([]rune(in.Question)) > 2000 || len(in.ThreadID) > 128 {
		return empty, domain.Errf(domain.CodeInvalidArgument, "a call ID and a question of at most 2000 characters are required")
	}
	if !a.IsOnline(s.agents.Now(), s.agents.OnlineWindow()) || a.Runtime.Away != "" || a.Runtime.RunnerInstance == "" || !slices.Contains(a.Runtime.FeatureList(), "aside") {
		return api.AsideAnswer{Error: "unavailable"}, nil
	}
	now := s.budgetNow()
	key := owner + ":" + in.CallID
	s.mu.Lock()
	ownerCalls, agentCalls, ownerPending, agentPending := 0, 0, 0, 0
	for k, b := range s.calls {
		if !b.busy && now.Sub(b.at) > time.Hour {
			delete(s.calls, k)
			continue
		}
		if b.owner == owner {
			ownerCalls++
		}
		if b.agent == a.ID {
			agentCalls++
		}
	}
	for _, p := range s.pending {
		if p.owner == owner {
			ownerPending++
		}
		if p.agentID == a.ID {
			agentPending++
		}
	}
	for id, times := range s.rates {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) < time.Minute {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(s.rates, id)
		} else {
			s.rates[id] = kept
		}
	}
	b := s.calls[key]
	if len(s.rates[owner]) >= 12 || ownerPending >= 2 || agentPending >= 1 {
		s.mu.Unlock()
		return empty, domain.Errf(domain.CodeRateLimited, "consultation rate or pending limit reached for this owner or agent")
	}
	if b == nil {
		if ownerCalls >= 32 || agentCalls >= 16 || len(s.calls) >= 4096 {
			s.mu.Unlock()
			return empty, domain.Errf(domain.CodeRateLimited, "consultation call limit reached for this owner or agent")
		}
		b = &asideBudget{owner: owner, agent: a.ID}
		s.calls[key] = b
	}
	if b.agent != a.ID {
		s.mu.Unlock()
		return empty, domain.Errf(domain.CodeInvalidArgument, "a voice call is bound to one agent")
	}
	if b.busy || b.count >= 10 || len(s.pending) >= 64 {
		s.mu.Unlock()
		return empty, domain.Errf(domain.CodeRateLimited, "one aside at a time and at most ten per call")
	}
	s.rates[owner] = append(s.rates[owner], now)
	p := &asidePending{item: api.Aside{ID: "aside_" + rand.Text(), Claim: rand.Text(), Question: in.Question, ThreadID: in.ThreadID, Deadline: time.Now().Add(s.timeout)}, agentID: a.ID, owner: owner, runner: a.Runtime.RunnerInstance, answer: make(chan api.AsideAnswer, 1)}
	b.busy = true
	b.count++
	b.at = now
	s.pending[p.item.ID] = p
	s.notify()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, p.item.ID)
		b.busy = false
		b.at = s.budgetNow()
		s.notify()
		s.mu.Unlock()
	}()
	timer := time.NewTimer(s.timeout)
	defer timer.Stop()
	select {
	case out := <-p.answer:
		latest, err := s.agents.Get(ctx, name)
		if err != nil {
			return empty, err
		}
		if latest.ID != p.agentID || latest.Owner != owner || latest.Runtime.RunnerInstance != p.runner {
			return empty, domain.Errf(domain.CodePermissionDenied, "agent identity changed during aside")
		}
		return out, nil
	case <-ctx.Done():
		return empty, ctx.Err()
	case <-timer.C:
		return api.AsideAnswer{Error: "timeout"}, nil
	}
}
func (s *AsideService) Claim(ctx context.Context, a *domain.Agent, runner string, wait time.Duration) ([]api.Aside, error) {
	if runner == "" || runner != a.Runtime.RunnerInstance {
		return nil, domain.Errf(domain.CodePermissionDenied, "runner instance does not match")
	}
	timer := time.NewTimer(min(max(wait, 0), 20*time.Second))
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		latest, err := s.agents.Get(ctx, string(a.Name))
		if err != nil {
			return nil, err
		}
		if latest.ID != a.ID || latest.TokenHash != a.TokenHash || latest.Owner != a.Owner || latest.Runtime.RunnerInstance != runner {
			return nil, domain.Errf(domain.CodePermissionDenied, "agent or runner changed while waiting for an aside")
		}
		s.mu.Lock()
		for _, p := range s.pending {
			if !p.claimed && p.agentID == a.ID && p.owner == a.Owner && p.runner == runner && time.Now().Before(p.item.Deadline) {
				p.claimed = true
				item := p.item
				s.mu.Unlock()
				return []api.Aside{item}, nil
			}
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, nil
		case <-ch:
		}
	}
}
func (s *AsideService) pendingFor(a *domain.Agent, id, runner, claim string) (*asidePending, error) {
	p := s.pending[id]
	if p == nil || !time.Now().Before(p.item.Deadline) {
		return nil, domain.Errf(domain.CodeNotFound, "aside has ended")
	}
	if !p.claimed || p.agentID != a.ID || p.owner != a.Owner || p.runner != runner || a.Runtime.RunnerInstance != runner || claim != p.item.Claim {
		return nil, domain.Errf(domain.CodePermissionDenied, "aside is bound to another runner")
	}
	return p, nil
}
func (s *AsideService) Active(a *domain.Agent, id, runner, claim string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, e := s.pendingFor(a, id, runner, claim)
	return e
}
func (s *AsideService) Answer(a *domain.Agent, id string, in api.AsideResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, e := s.pendingFor(a, id, in.Runner, in.Claim)
	if e != nil {
		return e
	}
	out := in.AsideAnswer
	if !slices.Contains([]string{"", "unavailable", "timeout", "busy", "no_session", "restricted"}, out.Error) {
		out.Error = "unavailable"
	}
	if out.Error != "" {
		out.Answer = ""
	}
	r := []rune(out.Answer)
	if len(r) > 2000 {
		out.Answer = string(r[:2000])
	}
	select {
	case p.answer <- out:
	default:
	}
	return nil
}
