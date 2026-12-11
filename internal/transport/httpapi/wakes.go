package httpapi

import (
	"net/http"
	"strconv"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func (s *Server) SetWakes(w *app.WakeService) { s.wakes = w }
func (s *Server) wakeRoutes(m *http.ServeMux) {
	for _, p := range []string{"GET /v1/wakes", "POST /v1/wakes", "GET /v1/wakes/{id}", "PATCH /v1/wakes/{id}", "PUT /v1/wakes/{id}", "DELETE /v1/wakes/{id}", "GET /v1/wakes/{id}/runs", "GET /v1/wakes/{id}/note", "POST /v1/wakes/{id}/run", "GET /v1/wakes/policy", "PATCH /v1/wakes/policy"} {
		m.HandleFunc(p, s.wakeCaller)
	}
}
func (s *Server) wakeCaller(w http.ResponseWriter, r *http.Request) {
	if s.wakes == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "this Hub does not support wakeups"))
		return
	}
	if s.isAdmin(r) {
		s.wakeRequest(w, r, s.actorOf(r))
		return
	}
	s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		s.wakeRequest(w, r, app.Actor{Agent: a})
	})(w, r)
}
func (s *Server) wakeDTO(r *http.Request, o *app.AutomationOut) *api.Wake {
	if o == nil {
		return nil
	}
	a := o.Automation
	out := &api.Wake{CreatedBy: a.CreatedBy, SkippedCount: a.SkippedCount, LastSkipReason: a.LastSkipReason, ID: a.ID, Agent: string(a.To), Name: a.Name, Note: a.Body, Project: a.Project, Cron: a.Cron, TZ: a.TZ, Enabled: a.Enabled, Busy: app.WakeBusy(a), DisabledReason: a.DisabledReason, LastRun: automationRunDTO(o.LastRun)}
	if !a.NextRunAt.IsZero() {
		v := a.NextRunAt
		out.NextRunAt = &v
	}
	if !a.StartsAt.IsZero() {
		v := a.StartsAt
		if a.Once {
			out.At = &v
		} else {
			out.StartsAt = &v
		}
	}
	if !a.EndsAt.IsZero() {
		v := a.EndsAt
		out.EndsAt = &v
	}
	if a.CondCmd != "" {
		out.Command, out.Match, out.EverySec, out.Mode, out.CooldownSec = a.CondCmd, a.CondMatch, a.CondEverySec, a.CondMode, a.CooldownSec
		if condition, reason := s.wakes.Condition(r.Context(), a); condition != nil {
			out.WaitingReason = reason
			if condition.LastCheckAt != nil {
				out.LastCheck = &api.WatchCheck{At: *condition.LastCheckAt, Result: condition.LastResult, Matched: condition.LastMatched}
			}
			if a.Enabled && condition.State == domain.WatchWatching {
				out.NextRunAt = condition.NextCheckAt
			}
		}
	}
	return out
}
func (s *Server) wakeRequest(w http.ResponseWriter, r *http.Request, by app.Actor) {
	ctx := r.Context()
	id := r.PathValue("id")
	agent := r.URL.Query().Get("agent")
	dry := dryRun(r)
	if r.URL.Path == "/v1/wakes/policy" {
		var v *string
		if r.Method == http.MethodPatch {
			var in api.WakePolicy
			if !decode(w, r, &in) {
				return
			}
			v = &in.Policy
		}
		p, e := s.wakes.Policy(ctx, by, agent, v, dry)
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, api.WakePolicy{Policy: p})
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/wakes/"+id+"/note" {
		wake, err := s.wakes.Note(ctx, by, id)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, 200, api.WakeNote{ID: wake.ID, Name: wake.Name, Note: wake.Body})
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/wakes/"+id+"/runs" {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		runs, e := s.wakes.Runs(ctx, by, id, limit)
		if e != nil {
			writeError(w, e)
			return
		}
		out := api.WakeRuns{Runs: []api.AutomationRun{}}
		for _, run := range runs {
			out.Runs = append(out.Runs, *automationRunDTO(run))
		}
		writeJSON(w, 200, out)
		return
	}
	if r.Method == http.MethodGet {
		if id != "" {
			o, e := s.wakes.Get(ctx, by, id)
			if e != nil {
				writeError(w, e)
				return
			}
			writeJSON(w, 200, s.wakeDTO(r, o))
			return
		}
		os, e := s.wakes.ListInProject(ctx, by, agent, r.URL.Query().Get("project"))
		if e != nil {
			writeError(w, e)
			return
		}
		out := api.WakeList{Wakes: []api.Wake{}}
		for _, o := range os {
			out.Wakes = append(out.Wakes, *s.wakeDTO(r, o))
		}
		writeJSON(w, 200, out)
		return
	}
	var out *app.WakeChange
	var e error
	switch {
	case id == "":
		var in api.WakeInput
		if !decode(w, r, &in) {
			return
		}
		out, e = s.wakes.Create(ctx, by, agent, app.WakeInput(in), dry)
	case r.Method == http.MethodDelete:
		out, e = s.wakes.Change(ctx, by, id, "remove", dry)
	case r.Method == http.MethodPut:
		var in api.WakeInput
		if !decode(w, r, &in) {
			return
		}
		out, e = s.wakes.Edit(ctx, by, id, app.WakeInput(in), dry)
	case r.Method == http.MethodPatch:
		var in api.WakePatch
		if !decode(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "enabled is required"))
			return
		}
		action := "pause"
		if *in.Enabled {
			action = "resume"
		}
		out, e = s.wakes.Change(ctx, by, id, action, dry)
	default:
		out, e = s.wakes.Change(ctx, by, id, "run", dry)
	}
	if e != nil {
		writeError(w, e)
		return
	}
	if !dry {
		if out.Automation != nil {
			id = out.Automation.Automation.ID
		}
		s.record(r, "wake.change", id, out.Status)
	}
	status := 200
	if r.Method == http.MethodPost && r.URL.Path == "/v1/wakes" && !dry {
		status = 201
	}
	writeJSON(w, status, api.WakeResult{Wake: s.wakeDTO(r, out.Automation), Status: out.Status, ApprovalID: out.ApprovalID, Run: automationRunDTO(out.Run)})
}
