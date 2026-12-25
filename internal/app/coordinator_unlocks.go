package app

import (
	"context"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// CoordinatorUnlockService: a project's coordinators may not change its
// code themselves (runners and session hooks enforce it); the project's
// owner can lift that for a while. Every unlock is kept for statistics.
type CoordinatorUnlockService struct {
	repo     domain.CoordinatorUnlockRepository
	projects *ProjectService
	ids      IDGenerator
	clock    Clock
}

func NewCoordinatorUnlockService(repo domain.CoordinatorUnlockRepository, projects *ProjectService, ids IDGenerator, clock Clock) *CoordinatorUnlockService {
	return &CoordinatorUnlockService{repo: repo, projects: projects, ids: ids, clock: clock}
}

// coordinatorOf finds agent (a name or alias) among the project's coordinators.
func (s *CoordinatorUnlockService) coordinatorOf(ctx context.Context, v *ProjectView, agent string) (domain.AgentName, error) {
	agent = strings.TrimSpace(agent)
	name := domain.AgentName(agent)
	if v.member(name) == nil && agent != "" {
		if a, err := s.projects.agents.Get(ctx, domain.AgentName(agent)); err == nil {
			name = a.Name
		}
	}
	m := v.member(name)
	if m == nil || m.Role != domain.ProjectRoleCoordinator {
		return "", domain.Errf(domain.CodeNotFound, "%q is not a coordinator of project %s", agent, v.Project.Name).
			WithSuggestion("see its coordinators with: myco project show --name %s", v.Project.Name)
	}
	return name, nil
}

func actorName(by Actor) string {
	switch {
	case by.Member != nil:
		return by.Member.Name
	case by.Agent != nil:
		return string(by.Agent.Name)
	}
	return "admin"
}

// Unlock lifts the limits of a coordinator of project for d (people who
// manage the project; not an agent, not a superagent acting for them).
func (s *CoordinatorUnlockService) Unlock(ctx context.Context, by Actor, project, agent string, d time.Duration, reason string) (*domain.CoordinatorUnlock, error) {
	v, err := s.projects.Get(ctx, by, project)
	if err != nil {
		return nil, err
	}
	if by.Via != nil || !s.projects.manages(by, v) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the owner of project %s may lift its coordinators' limits", v.Project.Name).
			WithSuggestion("ask the project's owner to run: myco project coordinator unlock --name %s --agent <coordinator> --for 30m", v.Project.Name)
	}
	if d <= 0 || d > domain.MaxCoordinatorUnlock {
		return nil, domain.Errf(domain.CodeInvalidArgument, "the unlock must last between 1 minute and 24 hours").WithSuggestion("use --for 30m")
	}
	if d < time.Minute {
		d = time.Minute
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 500 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "reason longer than 500 bytes")
	}
	name, err := s.coordinatorOf(ctx, v, agent)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	// One unlock in force at a time: a new one replaces the old.
	if _, err := s.repo.End(ctx, v.Project.Name, name, now); err != nil {
		return nil, err
	}
	u := &domain.CoordinatorUnlock{ID: s.ids.New("cul"), Project: v.Project.Name, Agent: name, By: actorName(by), Reason: reason, CreatedAt: now, ExpiresAt: now.Add(d)}
	return u, s.repo.Create(ctx, u)
}

// Lock puts the limits back before the unlock lapses (who may unlock, or
// the coordinator itself). It reports whether one was in force.
func (s *CoordinatorUnlockService) Lock(ctx context.Context, by Actor, project, agent string) (bool, error) {
	v, err := s.projects.Get(ctx, by, project)
	if err != nil {
		return false, err
	}
	name, err := s.coordinatorOf(ctx, v, agent)
	if err != nil {
		return false, err
	}
	self := by.Agent != nil && by.Agent.Name == name
	if !self && (by.Via != nil || !s.projects.manages(by, v)) {
		return false, denied("lock the coordinators of project " + v.Project.Name)
	}
	n, err := s.repo.End(ctx, v.Project.Name, name, s.clock.Now())
	return n > 0, err
}

// List returns a project's unlocks in force at or after since (zero: all
// kept), newest first; agent narrows them to one coordinator.
func (s *CoordinatorUnlockService) List(ctx context.Context, by Actor, project, agent string, since time.Time) ([]*domain.CoordinatorUnlock, error) {
	v, err := s.projects.Get(ctx, by, project)
	if err != nil {
		return nil, err
	}
	f := domain.CoordinatorUnlockFilter{Project: v.Project.Name, Since: since}
	if agent != "" {
		if f.Agent, err = s.coordinatorOf(ctx, v, agent); err != nil {
			return nil, err
		}
	}
	return s.repo.List(ctx, f)
}

// CoordinatorGuardProject is a project the agent coordinates, and until
// when its limits are lifted (zero: they hold).
type CoordinatorGuardProject struct {
	Project       string
	UnlockedUntil time.Time
}

// Guard tells an agent which (active) projects it coordinates and whether
// an unlock is in force for each: what its session hook asks before it
// refuses a change.
func (s *CoordinatorUnlockService) Guard(ctx context.Context, a *domain.Agent) ([]CoordinatorGuardProject, error) {
	ms, ps, err := s.projects.Of(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := []CoordinatorGuardProject{}
	for _, m := range ms {
		p := ps[m.Project]
		if p == nil || p.Archived || m.Role != domain.ProjectRoleCoordinator {
			continue
		}
		g := CoordinatorGuardProject{Project: p.Name}
		us, err := s.repo.List(ctx, domain.CoordinatorUnlockFilter{Project: p.Name, Agent: a.Name, Since: now})
		if err != nil {
			return nil, err
		}
		for _, u := range us {
			if u.ActiveAt(now) && u.Until().After(g.UnlockedUntil) {
				g.UnlockedUntil = u.Until()
			}
		}
		out = append(out, g)
	}
	return out, nil
}

// Window counts a coordinator's unlocks in force during [since, until) and
// how long the limits were lifted then, over all its projects.
func (s *CoordinatorUnlockService) Window(ctx context.Context, agent domain.AgentName, since, until time.Time) (int, time.Duration, error) {
	us, err := s.repo.List(ctx, domain.CoordinatorUnlockFilter{Agent: agent, Since: since})
	if err != nil {
		return 0, 0, err
	}
	n, total := 0, time.Duration(0)
	for _, u := range us {
		from, to := u.CreatedAt, u.Until()
		if from.Before(since) {
			from = since
		}
		if to.After(until) {
			to = until
		}
		if !to.After(from) {
			continue
		}
		n++
		total += to.Sub(from)
	}
	return n, total, nil
}
