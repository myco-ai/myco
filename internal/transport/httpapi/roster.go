package httpapi

import (
	"net/http"
	"sort"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// roster is GET /v1/roster?project=<name>: every member of a project (or,
// without one, every agent the caller can see) with what a coordinator
// weighs when handing out work. Quota numbers and pools follow the same
// visibility as anywhere else: another member's paid account stays unknown.
func (s *Server) roster(w http.ResponseWriter, r *http.Request) {
	out, err := s.buildRoster(r)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, out)
}

// buildRoster is the roster r asks for (its ?project=).
func (s *Server) buildRoster(r *http.Request) (api.Roster, error) {
	r = s.withQuotaReader(r)
	f, agents, err := s.coordinationInput(r)
	if err != nil {
		return api.Roster{}, err
	}
	if s.overview == nil {
		return api.Roster{}, domain.Errf(domain.CodeUnsupported, "agent states unavailable").WithSuggestion("upgrade the Hub")
	}
	states, err := s.overview.States(r.Context())
	if err != nil {
		return api.Roster{}, err
	}
	members := map[domain.AgentName]*domain.ProjectMember{}
	if f.Project != "" {
		by := s.actorOf(r)
		if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
			by = app.Actor{Agent: a}
		}
		p, e := s.projects.Get(r.Context(), by, f.Project)
		if e != nil {
			return api.Roster{}, e
		}
		for _, m := range p.Members {
			members[m.Agent] = m
		}
	}
	machines := map[string]string{}
	if s.machines != nil {
		if views, _, e := s.machines.List(r.Context()); e == nil {
			for _, v := range views {
				if !v.Legacy {
					machines[v.ID] = v.Name
				}
			}
		}
	}
	now := f.Until
	quotas := quotaReaderOf(r)
	homes := s.homes(r)
	scope := homes.context(r, f.Project)
	out := api.Roster{Version: 1, GeneratedAt: now, Project: f.Project, Members: []api.RosterMember{}, Pools: []api.QuotaPool{}}
	type pooled struct {
		pool  api.QuotaPool
		quota *api.Quota
	}
	pools := map[string]*pooled{}
	for _, a := range agents {
		// (a machine's node starts sessions; it takes no work itself)
		if a.Kind() == domain.KindMachine && f.Project == "" {
			continue
		}
		st := states[a.Name]
		cli := a.Runtime.CLI
		if cli == "" {
			cli = a.Binding.Harness
		}
		row := api.RosterMember{
			Name: string(a.Name), DisplayName: a.DisplayName, Kind: a.Kind(), Description: a.Description,
			Capabilities: a.Capabilities, Labels: a.Labels,
			MachineID: a.MachineID, Machine: machines[a.MachineID], Environment: a.Binding.Environment,
			CLI: cli, Model: a.Runtime.Model, Effort: a.Runtime.Effort, Access: a.Runtime.Access, MaxAccess: a.Runtime.MaxAccess,
			State: string(st.State), Online: st.Online, Away: rosterAway(a.Runtime, now),
			Queued: st.Queued, InProgress: st.InProgress, Held: st.Held, Stale: st.Stale,
		}
		if a.Kind() == domain.KindAgent {
			row.Provider = domain.AgentVendor(a)
			row.ThirdParty = domain.IsThirdParty(cli, row.Provider)
			row.ProviderLabel = domain.ProviderLabel(cli, row.Provider)
			if row.ThirdParty {
				for _, m := range a.Runtime.ModelList() {
					row.Models = append(row.Models, m.ID)
				}
			}
		}
		if row.State == "" {
			row.State = string(app.StateOffline)
		}
		row.OpenTasks = row.Queued + row.InProgress + row.Held + row.Stale
		home := homes.of(r.Context(), a)
		row.Projects, row.HomeProject = home.Projects, home.visibleHome()
		row.External = app.IsExternal(home.Home, home.All, scope)
		if m := members[a.Name]; m != nil {
			row.Role, row.Note, row.Group = string(m.Role), m.Note, m.Group
		}
		// (people, shell and machine nodes spend no model quota)
		if a.Kind() != domain.KindAgent {
			row.Quota = api.RosterQuota{Availability: "not_applicable"}
			out.Members = append(out.Members, row)
			continue
		}
		visible := s.mayReadQuota(r, a)
		q := s.visibleQuota(r, a)
		row.Quota = rosterQuota(q, now)
		row.Quota.Visible = visible
		if q != nil && quotas != nil {
			if id := quotas.Pool(r.Context(), a); id != "" {
				row.Quota.Pool = id
				p := pools[id]
				if p == nil {
					p = &pooled{pool: api.QuotaPool{ID: id, Provider: q.Provider, Plan: q.Plan}}
					pools[id] = p
				}
				p.pool.Members = append(p.pool.Members, row.Name)
				if p.quota == nil || quotaReadAt(q).After(quotaReadAt(p.quota)) {
					p.quota = q
				}
			}
		}
		out.Members = append(out.Members, row)
	}
	// A pool of one is its own account: no pool to speak of.
	ids := make([]string, 0, len(pools))
	for id, p := range pools {
		if len(p.pool.Members) > 1 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	alone := map[string]bool{}
	for id, p := range pools {
		if len(p.pool.Members) < 2 {
			alone[id] = true
		}
	}
	for i := range out.Members {
		if alone[out.Members[i].Quota.Pool] {
			out.Members[i].Quota.Pool = ""
		}
	}
	for _, id := range ids {
		p := pools[id]
		sum := rosterQuota(p.quota, now)
		p.pool.Availability, p.pool.At, p.pool.AgeSeconds, p.pool.Remaining, p.pool.Windows = sum.Availability, sum.At, sum.AgeSeconds, sum.Remaining, sum.Windows
		out.Pools = append(out.Pools, p.pool)
	}
	sort.SliceStable(out.Members, func(i, j int) bool {
		a, b := out.Members[i], out.Members[j]
		if (a.Role == string(domain.ProjectRoleCoordinator)) != (b.Role == string(domain.ProjectRoleCoordinator)) {
			return a.Role == string(domain.ProjectRoleCoordinator)
		}
		return a.Name < b.Name
	})
	return out, nil
}

// quotaReadAt is when q's numbers were last read: its own check, or a
// newer reading shared from the same account.
func quotaReadAt(q *api.Quota) time.Time {
	if q == nil {
		return time.Time{}
	}
	at := q.CheckedAt
	if q.At.After(at) {
		at = q.At
	}
	return at
}

// rosterQuota is q as a coordinator reads it. A nil q (none reported, or
// not visible to the caller) is unknown.
func rosterQuota(q *api.Quota, now time.Time) api.RosterQuota {
	out := api.RosterQuota{Availability: domain.QuotaAvailability(quotaFromAPI(q), now)}
	if q == nil {
		return out
	}
	out.Status, out.Plan = q.Status, q.Plan
	if at := quotaReadAt(q); !at.IsZero() {
		out.At = &at
		age := int64(now.Sub(at) / time.Second)
		if age < 0 {
			age = 0
		}
		out.AgeSeconds = &age
	}
	if out.Availability == "unknown" {
		return out
	}
	if rec := domain.QuotaRecoversAt(quotaFromAPI(q), now); !rec.IsZero() {
		out.RecoversAt = &rec
	}
	out.Windows = q.Windows
	// The tightest window still running decides what is left.
	left := -1.0
	for _, w := range q.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if w.Balance != nil {
			continue
		}
		v := 1 - w.Used
		if v < 0 {
			v = 0
		}
		if left < 0 || v < left {
			left = v
		}
	}
	if left >= 0 {
		out.Remaining = &left
	}
	return out
}

// Roster exposes a current presence reason, not the stored restart intent.
func rosterAway(runtime domain.Runtime, now time.Time) string {
	if runtime.Away == "updating" && !runtime.Updating(now) {
		return ""
	}
	return runtime.Away
}
