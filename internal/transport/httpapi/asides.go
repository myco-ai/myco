package httpapi

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
	"strconv"
	"time"
)

func (s *Server) SetAsides(a *app.AsideService) { s.asides = a }
func (s *Server) asideEnabled(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if s.e2e != nil && s.e2e.Enabled(r.Context()) {
		writeError(w, domain.Errf(domain.CodeE2ERequired, "private consultations require a sealed aside transport on an encrypted Hub"))
		return false
	}
	if s.asides != nil {
		return true
	}
	writeError(w, domain.Errf(domain.CodeUnsupported, "private asides are not enabled"))
	return false
}
func (s *Server) askAside(w http.ResponseWriter, r *http.Request) {
	if !s.asideEnabled(w, r) {
		return
	}
	var in api.AsideRequest
	if !decode(w, r, &in) {
		return
	}
	out, e := s.asides.Ask(r.Context(), s.forkActor(r), r.PathValue("name"), in)
	if e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) pullAsides(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.asideEnabled(w, r) {
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	out, e := s.asides.Claim(r.Context(), a, r.URL.Query().Get("runner"), time.Duration(n)*time.Second)
	if e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, api.Asides{Asides: out})
}
func (s *Server) activeAside(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.asideEnabled(w, r) {
		return
	}
	if e := s.asides.Active(a, r.PathValue("id"), r.URL.Query().Get("runner"), r.URL.Query().Get("claim")); e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
func (s *Server) answerAside(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.asideEnabled(w, r) {
		return
	}
	var in api.AsideResult
	if !decode(w, r, &in) {
		return
	}
	if e := s.asides.Answer(a, r.PathValue("id"), in); e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
