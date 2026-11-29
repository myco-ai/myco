package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/connectproto"
	"github.com/myco-ai/myco/internal/domain"
)

func (s *Server) SetConnect(c *app.ConnectService, proxies []netip.Prefix) {
	s.connect = c
	s.connectProxies = proxies
}
func (s *Server) connectRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/connect/hosts", s.connectAccounts)
	m.HandleFunc("POST /v1/connect/hosts", s.connectAccounts)
	for _, route := range []string{"GET /v1/connect/hosts/{host}", "DELETE /v1/connect/hosts/{host}", "POST /v1/connect/hosts/{host}/token", "POST /v1/connect/hosts/{host}/heartbeat"} {
		m.HandleFunc(route, s.connectHostRequest)
	}
}
func (s *Server) connectReady(w http.ResponseWriter) bool {
	if s.connect == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "myco Connect is not enabled on this account Hub").WithSuggestion("choose an upgraded account Hub with Connect enabled"))
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}
func connectBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "Connect request is too large"))
		return nil, false
	}
	return b, true
}
func (s *Server) connectIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	for _, prefix := range s.connectProxies {
		if prefix.Contains(ip) {
			if forwarded, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
				return forwarded.Unmap().String()
			}
		}
	}
	return ip.String()
}
func (s *Server) connectAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.connectReady(w) {
		return
	}
	// No agent/superagent, master admin, or other member can impersonate the
	// person's logged-in console for initial authorization.
	if !s.isAdmin(r) || superOf(r) != nil {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "Connect requires a personal console login"))
		return
	}
	by := s.actorOf(r)
	if by.Member == nil || by.Via != nil {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "Connect requires a personal console login"))
		return
	}
	if r.Method == "GET" {
		hs, err := s.connect.List(r.Context(), by)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, 200, api.ConnectHosts{Hosts: hs})
		return
	}
	raw, ok := connectBody(w, r)
	if !ok {
		return
	}
	var in api.ConnectRegister
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid Connect registration"))
		return
	}
	pub, err := base64.StdEncoding.DecodeString(in.PublicKey)
	if err != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid Connect public key"))
		return
	}
	nonce, err := connectproto.Verify(r, raw, pub, by.Member.ID, s.connect.Now())
	if err != nil {
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "invalid or expired Connect host proof"))
		return
	}
	dry := r.URL.Query().Get("dry_run") == "true"
	if !dry {
		if err = s.connect.Nonce(r.Context(), connectproto.HostID(pub), nonce); err != nil {
			writeError(w, err)
			return
		}
	}
	h, err := s.connect.Register(r.Context(), by, in, s.connectIP(r), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "connect.register", h.ID, "")
	}
	writeJSON(w, 200, h)
}
func (s *Server) connectHostRequest(w http.ResponseWriter, r *http.Request) {
	if !s.connectReady(w) {
		return
	}
	raw, ok := connectBody(w, r)
	if !ok {
		return
	}
	// No body fields or bearer credentials can substitute for host possession.
	if len(bytes.TrimSpace(raw)) != 0 && string(bytes.TrimSpace(raw)) != "{}" {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "Connect host operations take no parameters"))
		return
	}
	h, err := s.connect.Host(r.Context(), r.PathValue("host"))
	if err != nil {
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "invalid Connect host proof"))
		return
	}
	pub, err := base64.StdEncoding.DecodeString(h.PublicKey)
	if err != nil {
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "invalid Connect host proof"))
		return
	}
	nonce, err := connectproto.Verify(r, raw, pub, h.Owner, s.connect.Now())
	if err != nil {
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "invalid or expired Connect host proof"))
		return
	}
	dry := r.URL.Query().Get("dry_run") == "true"
	if !dry {
		if err = s.connect.Nonce(r.Context(), h.ID, nonce); err != nil {
			writeError(w, err)
			return
		}
	}
	switch {
	case r.Method == "GET":
		writeJSON(w, 200, app.ConnectView(h))
	case r.Method == "DELETE":
		v, e := s.connect.Delete(r.Context(), h.ID, dry)
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, v)
	case strings.HasSuffix(r.URL.Path, "/heartbeat"):
		if dry {
			writeJSON(w, 200, app.ConnectView(h))
			return
		}
		v, e := s.connect.Heartbeat(r.Context(), h.ID)
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, v)
	case strings.HasSuffix(r.URL.Path, "/token"):
		if dry {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "run tokens cannot be previewed"))
			return
		}
		token, e := s.connect.Token(r.Context(), h.ID)
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, api.ConnectToken{Token: token})
	}
}
