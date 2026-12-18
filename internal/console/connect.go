package console

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/service"
	qrcode "github.com/skip2/go-qrcode"
)

type connectAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type localConnectStatus struct {
	Enabled        bool                  `json:"enabled"`
	Host           *api.ConnectHost      `json:"host,omitempty"`
	CleanupPending bool                  `json:"cleanup_pending,omitempty"`
	Readiness      *api.ConnectReadiness `json:"readiness,omitempty"`
}

func (b *Backend) connectLocalDir(w http.ResponseWriter, r *http.Request) (string, bool) {
	if b.Local == nil {
		writeErr(w, &client.Error{Code: "unsupported", Message: "local Hub management is unavailable"})
		return "", false
	}
	name := r.URL.Query().Get("name")
	if !service.ValidHubName(name) {
		writeErr(w, &client.Error{Code: "invalid_argument", Message: "invalid local Hub name"})
		return "", false
	}
	return b.Local.hubDir(name), true
}
func (b *Backend) connectRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /app/local/connect/accounts", b.connectAccounts)
	m.HandleFunc("GET /app/local/connect", b.connectStatus)
	m.HandleFunc("POST /app/local/connect", b.connectRegister)
	m.HandleFunc("DELETE /app/local/connect", b.connectDisable)
	m.HandleFunc("GET /app/local/connect/qr", b.connectQR)
}
func (b *Backend) connectAccounts(w http.ResponseWriter, r *http.Request) {
	if b.Local == nil || b.Store == nil || b.Secrets == nil {
		writeJSON(w, 200, map[string]any{"accounts": []connectAccount{}})
		return
	}
	hubs, err := b.Store.List()
	if err != nil {
		writeErr(w, err)
		return
	}
	out := []connectAccount{}
	// Bound all discovery together; an unavailable saved workspace must not
	// indefinitely stall the public-access settings page.
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	for _, h := range hubs {
		source, err := connecthost.ValidateSource(h.URL)
		if err != nil {
			continue
		}
		token, err := b.Secrets.Get(h.ID)
		if err != nil {
			continue
		}
		cctx, stop := context.WithTimeout(ctx, time.Second)
		if !connecthost.Available(cctx, source) {
			stop()
			continue
		}
		who, err := connecthost.Account(cctx, source, token)
		stop()
		if err == nil && who.Member != nil {
			out = append(out, connectAccount{ID: h.ID, Name: h.Name})
		}
	}
	writeJSON(w, 200, map[string]any{"accounts": out})
}
func (b *Backend) connectStatus(w http.ResponseWriter, r *http.Request) {
	dir, ok := b.connectLocalDir(w, r)
	if !ok {
		return
	}
	s, err := connecthost.Load(dir)
	if os.IsNotExist(err) {
		writeJSON(w, 200, localConnectStatus{})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	v := localConnectStatus{Enabled: s.Enabled, Host: &s.Host, CleanupPending: !s.Enabled && s.Host.ID != "" && s.Host.State != "inactive"}
	if s.Enabled {
		health := connecthost.ReadReadiness(dir, time.Now())
		v.Readiness = &health
	}
	writeJSON(w, 200, v)
}
func (b *Backend) connectRegister(w http.ResponseWriter, r *http.Request) {
	dir, ok := b.connectLocalDir(w, r)
	if !ok {
		return
	}
	var in struct {
		Account string `json:"account"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		writeErr(w, &client.Error{Status: 400, Code: "invalid_argument", Message: "Connect accepts only a saved account identifier"})
		return
	}
	h, err := b.find(in.Account)
	if err != nil {
		writeErr(w, err)
		return
	}
	token, err := b.Secrets.Get(h.ID)
	if err != nil {
		writeErr(w, &client.Error{Code: "not_configured", Message: "sign in to the account Hub first"})
		return
	}
	// The browser cannot supply an origin or port: use this Hub's own recorded
	// local listener, created by the normal local-Hub flow before registration.
	vals := b.Local.hubEnvFor(r.URL.Query().Get("name"))
	u, err := url.Parse(vals[config.EnvHub])
	if err != nil {
		writeErr(w, &client.Error{Code: "not_configured", Message: "start the local workspace first"})
		return
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || !isLoopbackName(u.Hostname()) {
		writeErr(w, &client.Error{Code: "not_configured", Message: "start the local workspace before enabling Connect"})
		return
	}
	label := b.Local.Device
	if label == "" {
		label, _ = os.Hostname()
	}
	if label == "" {
		label = "computer"
	}
	if len([]rune(label)) > 48 {
		label = string([]rune(label)[:48])
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	v, err := connecthost.Register(ctx, dir, h.URL, token, label, port, r.URL.Query().Get("dry_run") == "true")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}
func (b *Backend) connectDisable(w http.ResponseWriter, r *http.Request) {
	dir, ok := b.connectLocalDir(w, r)
	if !ok {
		return
	}
	dry := r.URL.Query().Get("dry_run") == "true"
	// Refuse to report disabled while the recorded Hub still publishes its URL.
	// The App first reconfigures that Hub through its ordinary local-only flow.
	if !dry {
		if public := b.Local.publicURLNowFor(r.Context(), r.URL.Query().Get("name")); public != "" {
			writeErr(w, &client.Error{Code: "conflict", Message: "switch the local workspace back to local access before deleting Connect"})
			return
		}
	}
	h, err := connecthost.Disable(r.Context(), dir, dry)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, h)
}
func (b *Backend) connectQR(w http.ResponseWriter, r *http.Request) {
	dir, ok := b.connectLocalDir(w, r)
	if !ok {
		return
	}
	s, err := connecthost.Load(dir)
	if err != nil || !s.Enabled || s.Host.URL == "" {
		writeErr(w, &client.Error{Code: "not_configured", Message: "enable Connect first"})
		return
	}
	png, err := qrcode.Encode(s.Host.URL, qrcode.Medium, 224)
	if err != nil {
		writeErr(w, &client.Error{Code: "invalid_state", Message: "cannot encode Connect address"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"image": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}
