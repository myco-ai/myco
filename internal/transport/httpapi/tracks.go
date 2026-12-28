package httpapi

import (
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// SetTracks enables /v1/tracks (what agents are pushing forward).
func (s *Server) SetTracks(t *app.TrackService) { s.tracks = t }

func (s *Server) trackRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/tracks", s.adminOrAgent(s.track(s.listTracks)))
	m.HandleFunc("GET /v1/tracks/{id}", s.adminOrAgent(s.track(s.getTrack)))
	m.HandleFunc("POST /v1/tracks", s.adminOrAgent(s.track(s.startTrack)))
	m.HandleFunc("PATCH /v1/tracks/{id}", s.adminOrAgent(s.track(s.changeTrack)))
	m.HandleFunc("POST /v1/tracks/{id}/decide", s.admin(s.track(s.decideTrack)))
	m.HandleFunc("POST /v1/tracks/{id}/drop", s.admin(s.track(s.dropTrack)))
}

func (s *Server) track(h func(http.ResponseWriter, *http.Request, app.Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.tracks == nil {
			writeError(w, domain.Errf(domain.CodeNotFound, "tracks are not enabled on this hub"))
			return
		}
		if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
			h(w, r, app.Actor{Agent: a})
			return
		}
		h(w, r, s.actorOf(r))
	}
}

func (s *Server) listTracks(w http.ResponseWriter, r *http.Request, by app.Actor) {
	q := r.URL.Query()
	ts, err := s.tracks.List(r.Context(), by, q.Get("agent"), q.Get("project"), q.Get("state"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.TrackList{Tracks: ts})
}

func (s *Server) getTrack(w http.ResponseWriter, r *http.Request, by app.Actor) {
	t, err := s.tracks.Get(r.Context(), by, r.PathValue("id"))
	writeTrack(w, http.StatusOK, t, err)
}

func writeTrack(w http.ResponseWriter, status int, t *domain.Track, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, status, t)
}

// trackAgent: only an agent keeps tracks; people answer and end them.
func trackAgent(w http.ResponseWriter, by app.Actor) bool {
	if by.Agent == nil {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "only an agent keeps tracks, with its own token"))
	}
	return by.Agent != nil
}

func trackSteps(in []api.TrackStepInput) []app.TrackStepInput {
	out := make([]app.TrackStepInput, 0, len(in))
	for _, x := range in {
		out = append(out, app.TrackStepInput(x))
	}
	return out
}

func (s *Server) startTrack(w http.ResponseWriter, r *http.Request, by app.Actor) {
	var in api.TrackCreate
	if !trackAgent(w, by) || !decode(w, r, &in) {
		return
	}
	dry := dryRun(r)
	t, err := s.tracks.Start(r.Context(), by.Agent, app.TrackStart{Title: in.Title, Project: in.Project, Steps: trackSteps(in.Steps)}, dry)
	status := http.StatusCreated
	if dry {
		status = http.StatusOK
	}
	writeTrack(w, status, t, err)
}

func (s *Server) changeTrack(w http.ResponseWriter, r *http.Request, by app.Actor) {
	var in api.TrackUpdate
	if !trackAgent(w, by) || !decode(w, r, &in) {
		return
	}
	t, err := s.tracks.Change(r.Context(), by.Agent, r.PathValue("id"), app.TrackChange{
		Action: in.Action, Step: in.Step, Title: in.Title, StepTitle: in.StepTitle, Who: in.Who, Together: in.Together, Note: in.Note, Link: in.Link,
		NextNote: in.NextNote, NextLink: in.NextLink, Steps: trackSteps(in.Steps), Dropped: in.Dropped,
	}, dryRun(r))
	writeTrack(w, http.StatusOK, t, err)
}

func (s *Server) decideTrack(w http.ResponseWriter, r *http.Request, by app.Actor) {
	var in api.TrackDecide
	if !decode(w, r, &in) {
		return
	}
	name, _ := s.consoleIdentity(r)
	t, err := s.tracks.Decide(r.Context(), by, name, r.PathValue("id"), app.TrackDecision(in))
	writeTrack(w, http.StatusOK, t, err)
}

func (s *Server) dropTrack(w http.ResponseWriter, r *http.Request, by app.Actor) {
	var in api.TrackDrop
	if !decode(w, r, &in) {
		return
	}
	name, _ := s.consoleIdentity(r)
	t, err := s.tracks.Drop(r.Context(), by, name, r.PathValue("id"), in.Body)
	writeTrack(w, http.StatusOK, t, err)
}
