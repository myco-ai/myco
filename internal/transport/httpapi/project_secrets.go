package httpapi

import (
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// Project secrets: entered once by the project's owner, used by its agents.
// No route accepts or returns a value in the clear.

func (s *Server) requestProjectSecret(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.ProjectSecretRequest
	if !decode(w, r, &req) {
		return
	}
	out, err := s.secrets.RequestShared(r.Context(), a, req, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) projectSecrets(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.secretsEnabled(w) {
		return
	}
	out, err := s.secrets.ProjectSecrets(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putProjectSecret(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.secretsEnabled(w) {
		return
	}
	var in api.ProjectSecretValue
	if !decode(w, r, &in) {
		return
	}
	out, err := s.secrets.PutProjectSecret(r.Context(), c.by, r.PathValue("name"), r.PathValue("secret"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editProjectSecret(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.secretsEnabled(w) {
		return
	}
	var in api.ProjectSecretEdit
	if !decode(w, r, &in) {
		return
	}
	out, err := s.secrets.EditProjectSecret(r.Context(), c.by, r.PathValue("name"), r.PathValue("secret"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeProjectSecret(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.secretsEnabled(w) {
		return
	}
	out, err := s.secrets.RevokeProjectSecret(r.Context(), c.by, r.PathValue("name"), r.PathValue("secret"), dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sendProjectSecret(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.secretsEnabled(w) {
		return
	}
	var in api.ProjectSecretCopies
	if !decode(w, r, &in) {
		return
	}
	out, err := s.secrets.SendProjectSecret(r.Context(), c.by, r.PathValue("name"), r.PathValue("secret"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) projectSecretSends(w http.ResponseWriter, r *http.Request) {
	if !s.secretsEnabled(w) {
		return
	}
	out, err := s.secrets.Sends(r.Context(), s.actorOf(r))
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}
