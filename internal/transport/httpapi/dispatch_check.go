package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// projectHome is where an agent works: Projects the caller can see (names,
// earliest joined first), All its active projects (to tell Home and
// External, even when some are hidden from the caller), Home.
type projectHome struct {
	Projects []string
	All      []string
	Home     string
}

// homeCache answers projectHome per agent within one request.
type homeCache struct {
	s     *Server
	by    app.Actor
	sees  map[string]bool
	homes map[domain.AgentName]projectHome
}

func (s *Server) homes(r *http.Request) *homeCache {
	by := s.actorOf(r)
	if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
		by = app.Actor{Agent: a}
	}
	return &homeCache{s: s, by: by, sees: map[string]bool{}, homes: map[domain.AgentName]projectHome{}}
}

func (c *homeCache) of(ctx context.Context, a *domain.Agent) projectHome {
	if h, ok := c.homes[a.Name]; ok {
		return h
	}
	var h projectHome
	if c.s.projects != nil {
		if ms, byID, err := c.s.projects.Of(ctx, a.Name); err == nil {
			sort.SliceStable(ms, func(i, j int) bool { return ms[i].AddedAt.Before(ms[j].AddedAt) })
			for _, m := range ms {
				p := byID[m.Project]
				if p == nil || p.Archived {
					continue
				}
				h.All = append(h.All, p.Name)
				seen, ok := c.sees[p.Name]
				if !ok {
					seen = c.s.projects.Sees(ctx, c.by, p.Name)
					c.sees[p.Name] = seen
				}
				if seen {
					h.Projects = append(h.Projects, p.Name)
				}
			}
		}
	}
	h.Home = app.HomeProject(a.Labels, h.All)
	c.homes[a.Name] = h
	return h
}

// visibleHome is h.Home when the caller may see that project.
func (h projectHome) visibleHome() string {
	for _, p := range h.Projects {
		if p == h.Home {
			return p
		}
	}
	return ""
}

// context is the project a roster or pick is read for: the asked one,
// else the calling agent's own projects (none for people and admins).
func (c *homeCache) context(r *http.Request, project string) []string {
	if project != "" {
		return []string{project}
	}
	if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
		return c.of(r.Context(), a).All
	}
	return nil
}

// dispatchMember is a as the dispatch check sees it, with r's quota
// visibility.
func (s *Server) dispatchMember(r *http.Request, h *homeCache, a *domain.Agent, states map[domain.AgentName]app.AgentOverview, now time.Time) app.DispatchMember {
	m := app.DispatchMember{Agent: a, State: states[a.Name], Quota: "unknown"}
	if a.Kind() == domain.KindAgent {
		m.QuotaVisible = s.mayReadQuota(r, a)
		q := s.visibleQuota(r, a)
		m.Quota = domain.QuotaAvailability(quotaFromAPI(q), now)
		if at := quotaReadAt(q); q != nil && !at.IsZero() {
			age := now.Sub(at)
			if age < 0 {
				age = 0
			}
			m.QuotaAge = &age
		}
	}
	home := h.of(r.Context(), a)
	m.Projects, m.Home = home.All, home.Home
	return m
}

// checkDispatch runs the Hub's dispatch checks on a project coordinator's
// task (docs/task-board.md). It returns nil to let the task through, and
// lets anything it cannot judge through too (the send itself reports
// unknown recipients and projects).
func (s *Server) checkDispatch(r *http.Request, sender *domain.Agent, req api.SendRequest) *api.DispatchCheck {
	if req.Project == "" || (req.Type != "" && req.Type != string(domain.TypeTask)) || s.projects == nil || s.overview == nil {
		return nil
	}
	ctx := r.Context()
	v, coordinates, err := s.projects.Coordinates(ctx, sender, req.Project)
	if err != nil || !coordinates {
		return nil
	}
	target, err := s.agents.Get(ctx, req.To)
	if err != nil || target.Kind() != domain.KindAgent {
		return nil
	}
	states, err := s.overview.States(ctx)
	if err != nil {
		return nil
	}
	r = s.withQuotaReader(r)
	now := time.Now().UTC()
	homes := s.homes(r)
	in := app.DispatchInput{Sender: sender, Project: v.Project.Name, TaskID: req.ParentID}
	in.Target = s.dispatchMember(r, homes, target, states, now)
	in.TargetProjects = homes.of(ctx, target).Projects
	for _, m := range v.Members {
		if m.Agent == target.Name {
			in.TargetMember = true
			continue
		}
		a, err := s.agents.Get(ctx, string(m.Agent))
		if err != nil {
			continue
		}
		in.Members = append(in.Members, s.dispatchMember(r, homes, a, states, now))
	}
	return app.CheckDispatch(in)
}

// dispatchError is the error for a held-back task.
func dispatchError(c *api.DispatchCheck) api.Error {
	out := api.Error{Code: c.Check, Dispatch: c}
	var names []string
	for _, d := range c.Candidates {
		names = append(names, fmt.Sprintf("%s (queued %d, active %d, quota %s, model %s)", d.Name, d.Queued, d.InProgress, d.Quota, orUnknown(d.Model)))
	}
	switch c.Check {
	case api.DispatchWrongProject:
		where := "a project you cannot see"
		if len(c.TargetProjects) > 0 {
			where = strings.Join(c.TargetProjects, ", ")
		} else if len(c.Reasons) > 0 && c.Reasons[0] == "not_member" {
			where = "no project of yours"
		}
		out.Message = fmt.Sprintf("%s does not work for project %s: it works for %s", c.Target, c.Project, where)
	case api.DispatchOverloaded:
		out.Message = fmt.Sprintf("%s already has %s tasks queued or at work, and a member with the same skills is idle", c.Target, strings.TrimPrefix(firstReason(c.Reasons), "queue="))
	default:
		out.Message = fmt.Sprintf("%s cannot take the task now (%s)", c.Target, strings.Join(c.Reasons, ", "))
	}
	if len(names) > 0 {
		out.Suggestion = "send it to " + strings.Join(names, "; ") + " instead"
	} else {
		out.Suggestion = "nobody in the project with the same skills is free: add someone (see dispatch.next_steps)"
	}
	if len(c.Reasons) > 0 && c.Reasons[0] == "not_member" {
		out.Suggestion += ", or add it to the project first (myco project add): project tasks go to members only"
	} else {
		out.Suggestion += ", or resend with --force --reason \"<why>\" (recorded)"
	}
	return out
}

func firstReason(r []string) string {
	if len(r) == 0 {
		return ""
	}
	return r[0]
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// recordOverride keeps a forced task for stats coordinator; failing to
// record does not undo the send.
func (s *Server) recordOverride(ctx context.Context, sender *domain.Agent, m *domain.Message, c *api.DispatchCheck, reason string) {
	if s.coordStats == nil || c == nil || m == nil {
		return
	}
	err := s.coordStats.RecordOverride(ctx, domain.DispatchOverride{MessageID: m.ID, Sender: sender.Name, Target: domain.AgentName(c.Target),
		Project: c.Project, Checks: []string{c.Check}, Reason: reason, At: m.CreatedAt})
	if err != nil {
		s.log.Warn("record dispatch override", "message_id", m.ID, "err", err)
	}
}

// pickNextSteps says how to add someone when a pick found nobody
// available: copy a member with the skill, or invite a cloud agent.
func (s *Server) pickNextSteps(r *http.Request, homes *homeCache, project, skill string, agents []*domain.Agent, states map[domain.AgentName]app.AgentOverview, now time.Time) []api.NextStep {
	if project == "" {
		if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
			project = homes.of(r.Context(), a).Home
		}
	}
	var members []app.DispatchMember
	for _, a := range agents {
		m := app.DispatchMember{Agent: a, State: states[a.Name], Quota: domain.QuotaAvailability(a.Runtime.Quota, now), QuotaVisible: true}
		members = append(members, m)
	}
	var skills []string
	if skill != "" {
		skills = []string{strings.ToLower(skill)}
	}
	return app.AddMemberSteps(project, skills, members, "")
}
