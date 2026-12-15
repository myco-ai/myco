package httpapi

import (
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func (s *Server) SetPush(p *app.PushService) { s.push = p }
func (s *Server) pushRoutes(m *http.ServeMux) {
	for _, pattern := range []string{"GET /v1/console/push-device", "PUT /v1/console/push-device", "DELETE /v1/console/push-device"} {
		m.HandleFunc(pattern, s.admin(s.pushDevice))
	}
}
func (s *Server) pushDevice(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "upgrade the Hub to register push notifications"))
		return
	}
	t, ok := s.consoleToken(r)
	if !ok || superOf(r) != nil || t.MemberID == "" {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "push registration requires your personal console device"))
		return
	}
	_, owner := s.consoleIdentity(r)
	if owner == "" || owner != t.MemberID {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "a personal device identity is required"))
		return
	}
	var out *api.PushDeviceStatus
	var err error
	switch r.Method {
	case http.MethodPut:
		var in api.PushDeviceRegistration
		if !decode(w, r, &in) {
			return
		}
		out, err = s.push.Register(r.Context(), owner, t.ID, in)
		if err == nil {
			s.audit.Record(r.Context(), s.actorOf(r), "push.register", t.ID, "")
		}
	case http.MethodDelete:
		err = s.push.Revoke(r.Context(), owner, t.ID)
		if err == nil {
			s.audit.Record(r.Context(), s.actorOf(r), "push.revoke", t.ID, "")
			out = &api.PushDeviceStatus{Supported: true, Configured: s.push.Configured()}
		}
	default:
		out, err = s.push.Status(r.Context(), owner, t.ID)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
