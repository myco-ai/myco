package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

type asideAgentRepo struct {
	domain.AgentRepository
	mu     sync.Mutex
	a      domain.Agent
	agents map[domain.AgentName]domain.Agent
}

func (r *asideAgentRepo) Get(_ context.Context, n domain.AgentName) (*domain.Agent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.a
	if n != a.Name {
		if extra, ok := r.agents[n]; ok {
			return &extra, nil
		}
		return nil, domain.Errf(domain.CodeNotFound, "missing")
	}
	return &a, nil
}
func asideRig() (*AsideService, *asideAgentRepo, Actor) {
	now := time.Now()
	repo := &asideAgentRepo{a: domain.Agent{ID: "agent-id", Name: "worker", Owner: "person", LastSeenAt: now, Runtime: domain.Runtime{Features: "aside", RunnerInstance: "runner"}}}
	agents := NewAgentService(repo, nil, nil, SystemClock{}, time.Minute, nil)
	s := NewAsideService(agents, nil)
	s.timeout = 100 * time.Millisecond
	return s, repo, Actor{Member: &domain.Member{ID: "person", Role: domain.RoleMember}}
}
func TestAsideOwnerPermissionAndAvailability(t *testing.T) {
	s, r, owner := asideRig()
	for _, actor := range []Actor{{Member: &domain.Member{ID: "other", Role: domain.RoleAdmin}}, {Agent: &r.a}, {Member: owner.Member, Via: &r.a}, {}} {
		if _, e := s.Ask(context.Background(), actor, "worker", api.AsideRequest{CallID: "call-1234", Question: "q"}); !domain.IsCode(e, domain.CodePermissionDenied) {
			t.Fatalf("actor %#v: %v", actor, e)
		}
	}
	r.a.Runtime.Features = ""
	out, e := s.Ask(context.Background(), owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "q"})
	if e != nil || out.Error != "unavailable" {
		t.Fatalf("old runner: %+v %v", out, e)
	}
}
func TestAsideTimeoutCancelAndMemoryErasure(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		s, _, owner := asideRig()
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		out, e := s.Ask(ctx, owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "private"})
		cancel()
		if cancelled && e != context.Canceled {
			t.Fatal(e)
		}
		if !cancelled && (e != nil || out.Error != "timeout") {
			t.Fatalf("%+v %v", out, e)
		}
		s.mu.Lock()
		n := len(s.pending)
		s.mu.Unlock()
		if n != 0 {
			t.Fatal("private content retained")
		}
	}
}
func TestAsideClaimsBoundToIdentityAndCallBudget(t *testing.T) {
	s, repo, owner := asideRig()
	s.timeout = time.Second
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		done := make(chan api.AsideAnswer, 1)
		go func() {
			out, e := s.Ask(ctx, owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "private"})
			if e != nil {
				done <- api.AsideAnswer{Error: e.Error()}
				return
			}
			done <- out
		}()
		items, e := s.Claim(ctx, &repo.a, "runner", time.Second)
		if e != nil || len(items) != 1 {
			t.Fatalf("claim %v %v", items, e)
		}
		item := items[0]
		if _, e = s.Ask(ctx, owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "concurrent"}); !domain.IsCode(e, domain.CodeRateLimited) {
			t.Fatal(e)
		}
		wrong := repo.a
		wrong.ID = "new-agent"
		if e = s.Active(&wrong, item.ID, "runner", item.Claim); !domain.IsCode(e, domain.CodePermissionDenied) {
			t.Fatal(e)
		}
		if e = s.Answer(&repo.a, item.ID, api.AsideResult{Runner: "runner", Claim: "wrong", AsideAnswer: api.AsideAnswer{Answer: "leak"}}); !domain.IsCode(e, domain.CodePermissionDenied) {
			t.Fatal(e)
		}
		if e = s.Answer(&repo.a, item.ID, api.AsideResult{Runner: "runner", Claim: item.Claim, AsideAnswer: api.AsideAnswer{Answer: strings.Repeat("答", 2100)}}); e != nil {
			t.Fatal(e)
		}
		out := <-done
		if len([]rune(out.Answer)) != 2000 {
			t.Fatalf("clip %+v", out)
		}
		if e = s.Active(&repo.a, item.ID, "runner", item.Claim); !domain.IsCode(e, domain.CodeNotFound) {
			t.Fatal(e)
		}
	}
	if _, e := s.Ask(ctx, owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "eleven"}); !domain.IsCode(e, domain.CodeRateLimited) {
		t.Fatal(e)
	}
}
func TestAsideOwnerChangeCannotDeliverAnswer(t *testing.T) {
	s, repo, owner := asideRig()
	s.timeout = time.Second
	done := make(chan error, 1)
	go func() {
		_, e := s.Ask(context.Background(), owner, "worker", api.AsideRequest{CallID: "call-1234", Question: "private"})
		done <- e
	}()
	items, e := s.Claim(context.Background(), &repo.a, "runner", time.Second)
	if e != nil || len(items) != 1 {
		t.Fatalf("%v %v", items, e)
	}
	a := repo.a
	repo.mu.Lock()
	repo.a.Owner = "someone-else"
	repo.mu.Unlock()
	_ = s.Answer(&a, items[0].ID, api.AsideResult{Runner: "runner", Claim: items[0].Claim, AsideAnswer: api.AsideAnswer{Answer: "private"}})
	if e = <-done; !domain.IsCode(e, domain.CodePermissionDenied) {
		t.Fatal(e)
	}
}

func TestAsideOwnerExhaustionDoesNotBlockAnotherOwner(t *testing.T) {
	s, repo, owner := asideRig()
	s.timeout = 5 * time.Second
	other := repo.a
	other.ID = "agent-second"
	other.Name = "second"
	other.Owner = "other-person"
	repo.agents = map[domain.AgentName]domain.Agent{"second": other}
	ask := func(actor Actor, a domain.Agent, call string) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			_, e := s.Ask(context.Background(), actor, string(a.Name), api.AsideRequest{CallID: call, Question: "q"})
			done <- e
		}()
		items, e := s.Claim(context.Background(), &a, "runner", time.Second)
		if e != nil || len(items) != 1 {
			t.Fatalf("claim %v", e)
		}
		if e = s.Answer(&a, items[0].ID, api.AsideResult{Runner: "runner", Claim: items[0].Claim, AsideAnswer: api.AsideAnswer{Error: "unavailable"}}); e != nil {
			t.Fatal(e)
		}
		if e = <-done; e != nil {
			t.Fatal(e)
		}
	}
	for i := 0; i < 12; i++ {
		ask(owner, repo.a, fmt.Sprintf("owner-call-%d", i))
	}
	if _, e := s.Ask(context.Background(), owner, "worker", api.AsideRequest{CallID: "exhausted-call", Question: "q"}); !domain.IsCode(e, domain.CodeRateLimited) {
		t.Fatal(e)
	}
	ask(Actor{Member: &domain.Member{ID: other.Owner}}, other, "other-owner-call")
}
func TestAsideOwnerPendingDoesNotBlockAnotherOwner(t *testing.T) {
	s, repo, owner := asideRig()
	s.timeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo.agents = map[domain.AgentName]domain.Agent{}
	for _, name := range []string{"third", "fourth", "other"} {
		a := repo.a
		a.ID = "agent-" + name
		a.Name = domain.AgentName(name)
		if name == "other" {
			a.Owner = "other-person"
		}
		repo.agents[a.Name] = a
	}
	var waiting []chan error
	for _, name := range []string{"worker", "third"} {
		done := make(chan error, 1)
		waiting = append(waiting, done)
		go func(name string) {
			_, e := s.Ask(ctx, owner, name, api.AsideRequest{CallID: "pending-" + name, Question: "q"})
			done <- e
		}(name)
		a, _ := repo.Get(ctx, domain.AgentName(name))
		items, e := s.Claim(ctx, a, "runner", time.Second)
		if e != nil || len(items) != 1 {
			t.Fatal(e)
		}
	}
	if _, e := s.Ask(ctx, owner, "fourth", api.AsideRequest{CallID: "pending-fourth", Question: "q"}); !domain.IsCode(e, domain.CodeRateLimited) {
		t.Fatal(e)
	}
	other := repo.agents["other"]
	done := make(chan error, 1)
	go func() {
		_, e := s.Ask(ctx, Actor{Member: &domain.Member{ID: other.Owner}}, "other", api.AsideRequest{CallID: "pending-other", Question: "q"})
		done <- e
	}()
	items, e := s.Claim(ctx, &other, "runner", time.Second)
	if e != nil || len(items) != 1 {
		t.Fatal("one owner blocked another")
	}
	_ = s.Answer(&other, items[0].ID, api.AsideResult{Runner: "runner", Claim: items[0].Claim, AsideAnswer: api.AsideAnswer{Error: "unavailable"}})
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	cancel()
	for _, done := range waiting {
		<-done
	}
}
