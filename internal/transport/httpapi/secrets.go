package httpapi

import (
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/e2e"
)

// SetSecrets enables secrets.
func (s *Server) SetSecrets(v *app.SecretService) { s.secrets = v }

// secretRoutes: an agent's own secrets (/v1/me/...) and a member's view of
// the secrets they own (/v1/console/secrets). No route carries a value in
// the clear: values arrive sealed through the secret_request approval.
func (s *Server) secretRoutes(m *http.ServeMux) {
	m.HandleFunc("PUT /v1/me/secret-key", s.agent(s.putSecretKey))
	m.HandleFunc("GET /v1/me/secrets", s.agent(s.mySecrets))
	m.HandleFunc("POST /v1/me/secrets", s.agent(s.registerSecret))
	m.HandleFunc("POST /v1/me/secrets/requests", s.agent(s.requestSecret))
	m.HandleFunc("POST /v1/me/secrets/use", s.agent(s.useSecrets))
	m.HandleFunc("GET /v1/me/secrets/{name}", s.agent(s.mySecret))
	m.HandleFunc("DELETE /v1/me/secrets/{name}", s.agent(s.revokeMySecret))
	m.HandleFunc("GET /v1/me/secret-deliveries", s.agent(s.secretDeliveries))
	m.HandleFunc("POST /v1/me/secret-deliveries/{id}/ack", s.agent(s.ackSecretDelivery))
	m.HandleFunc("GET /v1/console/secrets", s.admin(s.ownedSecrets))
	m.HandleFunc("GET /v1/console/secrets/{id}", s.admin(s.ownedSecret))
	m.HandleFunc("DELETE /v1/console/secrets/{id}", s.admin(s.revokeOwnedSecret))
}

func (s *Server) secretsEnabled(w http.ResponseWriter) bool {
	if s.secrets == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "secrets are not enabled on this hub").WithSuggestion("upgrade the hub to v0.25.17 or later"))
		return false
	}
	return true
}

func (s *Server) secretOut(r *http.Request, sec *domain.Secret, waiting map[string]bool) api.Secret {
	return s.secrets.DTO(r.Context(), sec, waiting[sec.ID])
}

func (s *Server) putSecretKey(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.SecretKey
	if !decode(w, r, &req) {
		return
	}
	out, err := s.secrets.PutKey(r.Context(), a, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) mySecrets(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	list, err := s.secrets.List(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	waiting := s.secrets.Waiting(r.Context(), a.Name)
	out := api.SecretList{Secrets: []api.Secret{}}
	for _, sec := range list {
		out.Secrets = append(out.Secrets, s.secretOut(r, sec, waiting))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) mySecret(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	sec, err := s.secrets.Get(r.Context(), a, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.secretOut(r, sec, s.secrets.Waiting(r.Context(), a.Name)))
}

func (s *Server) requestSecret(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.SecretRequest
	if !decode(w, r, &req) {
		return
	}
	sec, err := s.secrets.Request(r.Context(), a, req, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
}

func (s *Server) registerSecret(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.SecretRegister
	if !decode(w, r, &req) {
		return
	}
	sec, err := s.secrets.Register(r.Context(), a, req, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
}

func (s *Server) useSecrets(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.SecretUse
	if !decode(w, r, &req) {
		return
	}
	res, list, err := s.secrets.Use(r.Context(), a, req)
	if err != nil {
		writeError(w, err)
		return
	}
	res.Secrets = []api.Secret{}
	for _, sec := range list {
		res.Secrets = append(res.Secrets, s.secretOut(r, sec, nil))
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) revokeMySecret(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	if dryRun(r) {
		sec, err := s.secrets.Get(r.Context(), a, r.PathValue("name"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
		return
	}
	sec, err := s.secrets.RevokeMine(r.Context(), a, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
}

func (s *Server) secretDeliveries(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	list, err := s.secrets.Deliveries(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, api.SecretDeliveryList{Deliveries: list})
}

func (s *Server) ackSecretDelivery(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.secretsEnabled(w) {
		return
	}
	var req api.SecretAck
	if !decode(w, r, &req) {
		return
	}
	if err := s.secrets.Ack(r.Context(), a, r.PathValue("id"), req.Version); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) ownedSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.secretsEnabled(w) {
		return
	}
	list, err := s.secrets.Owned(r.Context(), s.actorOf(r))
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.SecretList{Secrets: []api.Secret{}}
	waiting := map[domain.AgentName]map[string]bool{}
	for _, sec := range list {
		if waiting[sec.Agent] == nil {
			waiting[sec.Agent] = s.secrets.Waiting(r.Context(), sec.Agent)
		}
		out.Secrets = append(out.Secrets, s.secretOut(r, sec, waiting[sec.Agent]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ownedSecret(w http.ResponseWriter, r *http.Request) {
	if !s.secretsEnabled(w) {
		return
	}
	sec, key, err := s.secrets.OwnedOne(r.Context(), s.actorOf(r), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	out := s.secretOut(r, sec, s.secrets.Waiting(r.Context(), sec.Agent))
	if key != nil {
		out.Recipient = &api.SecretKey{Enc: key.Enc, Sign: key.Sign, Fingerprint: secretFingerprint(key)}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeOwnedSecret(w http.ResponseWriter, r *http.Request) {
	if !s.secretsEnabled(w) {
		return
	}
	if dryRun(r) {
		sec, _, err := s.secrets.OwnedOne(r.Context(), s.actorOf(r), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
		return
	}
	sec, err := s.secrets.RevokeOwned(r.Context(), s.actorOf(r), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.secretOut(r, sec, nil))
}

func secretFingerprint(k *domain.SecretKey) string {
	return e2e.Fingerprint(e2e.PublicKeys{Enc: k.Enc, Sign: k.Sign})
}
