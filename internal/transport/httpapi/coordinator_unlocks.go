package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// SetCoordinatorUnlocks enables the coordinator limits' unlocks (v0.25.26).
func (s *Server) SetCoordinatorUnlocks(u *app.CoordinatorUnlockService) { s.coordUnlocks = u }

// Coordinators do not change a project's code themselves; its owner can
// lift that for a while. Runners and session hooks ask GET
// /v1/coordinator/guard before they refuse a change.
func (s *Server) coordinatorUnlockRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/projects/{name}/coordinator/unlocks", s.projectCaller(s.listCoordinatorUnlocks))
	m.HandleFunc("POST /v1/projects/{name}/coordinator/unlock", s.projectCaller(s.unlockCoordinator))
	m.HandleFunc("POST /v1/projects/{name}/coordinator/lock", s.projectCaller(s.lockCoordinator))
	m.HandleFunc("GET /v1/coordinator/guard", s.agent(s.coordinatorGuard))
}

func (s *Server) unlocksEnabled(w http.ResponseWriter) bool {
	if s.coordUnlocks == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "coordinator unlocks are not enabled on this hub"))
		return false
	}
	return true
}

func unlockDTO(u *domain.CoordinatorUnlock, now time.Time) api.CoordinatorUnlock {
	out := api.CoordinatorUnlock{ID: u.ID, Project: u.Project, Agent: string(u.Agent), By: u.By, Reason: u.Reason,
		CreatedAt: u.CreatedAt, ExpiresAt: u.ExpiresAt, Until: u.Until(), Active: u.ActiveAt(now)}
	if !u.EndedAt.IsZero() {
		t := u.EndedAt
		out.EndedAt = &t
	}
	return out
}

func (s *Server) listCoordinatorUnlocks(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.unlocksEnabled(w) {
		return
	}
	var since time.Time
	if raw := r.URL.Query().Get("since"); raw != "" {
		var err error
		if since, err = app.StatsSince(raw, time.Now()); err != nil {
			writeError(w, err)
			return
		}
	}
	us, err := s.coordUnlocks.List(r.Context(), c.by, r.PathValue("name"), r.URL.Query().Get("agent"), since)
	if err != nil {
		writeError(w, err)
		return
	}
	now := time.Now()
	out := api.CoordinatorUnlockList{Project: r.PathValue("name"), Unlocks: []api.CoordinatorUnlock{}}
	for _, u := range us {
		out.Project = u.Project
		out.Unlocks = append(out.Unlocks, unlockDTO(u, now))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) unlockCoordinator(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.unlocksEnabled(w) {
		return
	}
	var req api.CoordinatorUnlockRequest
	if !decode(w, r, &req) {
		return
	}
	u, err := s.coordUnlocks.Unlock(r.Context(), c.by, r.PathValue("name"), req.Agent, time.Duration(req.Seconds)*time.Second, req.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.coordinator_unlock", u.Project, fmt.Sprintf("%s until %s", u.Agent, u.ExpiresAt.Format(time.RFC3339)))
	writeJSON(w, http.StatusCreated, unlockDTO(u, time.Now()))
}

func (s *Server) lockCoordinator(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.unlocksEnabled(w) {
		return
	}
	var req api.CoordinatorLockRequest
	if !decode(w, r, &req) {
		return
	}
	ended, err := s.coordUnlocks.Lock(r.Context(), c.by, r.PathValue("name"), req.Agent)
	if err != nil {
		writeError(w, err)
		return
	}
	if ended {
		s.recordAs(r, c.by, "project.coordinator_lock", r.PathValue("name"), req.Agent)
	}
	writeJSON(w, http.StatusOK, api.CoordinatorLockResult{Project: r.PathValue("name"), Agent: req.Agent, Ended: ended})
}

func (s *Server) coordinatorGuard(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.unlocksEnabled(w) || s.projects == nil {
		return
	}
	ps, err := s.coordUnlocks.Guard(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.CoordinatorGuard{Agent: string(a.Name), Projects: []api.CoordinatorGuardProject{}}
	for _, p := range ps {
		g := api.CoordinatorGuardProject{Project: p.Project}
		if !p.UnlockedUntil.IsZero() {
			t := p.UnlockedUntil
			g.UnlockedUntil = &t
		}
		out.Projects = append(out.Projects, g)
	}
	writeJSON(w, http.StatusOK, out)
}
