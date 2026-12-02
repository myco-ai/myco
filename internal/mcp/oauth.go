package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

var ErrOAuth = errors.New("MCP sign-in failed; sign in again on the target computer")
var ErrOAuthClient = errors.New("MCP OAuth client is incomplete; set its client ID in the definition and client secret locally")

// Login contains public authorization instructions only.
type Login struct {
	FlowID           string    `json:"flow_id"`
	AuthorizationURL string    `json:"authorization_url"`
	RedirectURI      string    `json:"redirect_uri"`
	ExpiresAt        time.Time `json:"expires_at"`
}
type pending struct {
	hub                                                         string
	definition                                                  domain.MCPDefinition
	verifier, state, client, endpoint, revoke, issuer, redirect string
	clientSecret, tokenAuth, resource                           string
	credentials                                                 oauthClientState
	expires                                                     time.Time
	server                                                      *http.Server
	listener                                                    net.Listener
	done                                                        chan struct{}
	stopOnce                                                    sync.Once
}
type Manager struct {
	Store     Store
	HTTP      *http.Client
	Now       func() time.Time
	observers map[string]func(Status)
	mu        sync.Mutex
	refreshMu sync.Mutex
	flows     map[string]*pending
}

func NewManager(s Store) *Manager {
	return &Manager{Store: s, HTTP: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, flows: map[string]*pending{}}
}
func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
func nonce() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic("secure random unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func localURL(u *url.URL) bool {
	return u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
}
func safeURL(raw string, loop bool) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Host != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && (u.Scheme == "https" || loop && u.Scheme == "http" && localURL(u))
}
func (m *Manager) request(ctx context.Context, method, endpoint string, body io.Reader, content string, out any, client ...Credential) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return nil, ErrOAuth
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	req.Header.Set("Accept", "application/json")
	if len(client) > 0 && client[0].TokenAuthMethod == "client_secret_basic" {
		req.SetBasicAuth(url.QueryEscape(client[0].ClientID), url.QueryEscape(client[0].ClientSecret))
	}
	resp, e := m.HTTP.Do(req)
	if e != nil {
		return nil, ErrOAuth
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, ErrOAuth
	}
	if out != nil {
		b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
		if e != nil || len(b) > 1<<20 || json.Unmarshal(b, out) != nil {
			return resp, ErrOAuth
		}
	}
	return resp, nil
}
func (m *Manager) post(ctx context.Context, endpoint string, in, out any) error {
	b, _ := json.Marshal(in)
	_, e := m.request(ctx, "POST", endpoint, bytes.NewReader(b), "application/json", out)
	return e
}

var metadataURL = regexp.MustCompile(`(?i)resource_metadata\s*=\s*"?([^",\s]+)`)

type authMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
	TokenAuth             []string `json:"token_endpoint_auth_methods_supported"`
	Scopes                []string `json:"-"`
	Resource              string   `json:"-"`
}

func (m *Manager) discover(ctx context.Context, d domain.MCPDefinition) (authMetadata, error) {
	var zero authMetadata
	resource, _ := url.Parse(d.URL)
	loop := localURL(resource)
	// Initialization is read-only and reveals the protected resource challenge.
	init := bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"myco","version":"1"}}}`)
	req, _ := http.NewRequestWithContext(ctx, "POST", d.URL, init)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, e := m.HTTP.Do(req)
	if e != nil {
		return zero, ErrOAuth
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		return zero, ErrOAuth
	}
	origin := resource.Scheme + "://" + resource.Host
	paths := []string{origin + "/.well-known/oauth-protected-resource" + resource.Path, origin + "/.well-known/oauth-protected-resource"}
	if hit := metadataURL.FindStringSubmatch(resp.Header.Get("WWW-Authenticate")); len(hit) > 1 {
		paths = []string{hit[1]}
	}
	var pr struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
		Scopes   []string `json:"scopes_supported"`
	}
	found := false
	for _, p := range paths {
		if !safeURL(p, loop) {
			continue
		}
		if _, e = m.request(ctx, "GET", p, nil, "", &pr); e == nil {
			found = true
			break
		}
	}
	if !found || !resourceMatches(d.URL, pr.Resource) || len(pr.Servers) == 0 {
		return zero, ErrOAuth
	}
	issuer := pr.Servers[0]
	if !safeURL(issuer, loop) {
		return zero, ErrOAuth
	}
	as, _ := url.Parse(issuer)
	candidates := []string{as.Scheme + "://" + as.Host + "/.well-known/oauth-authorization-server" + strings.TrimRight(as.Path, "/"), strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration"}
	var meta authMetadata
	found = false
	for _, p := range candidates {
		if _, e = m.request(ctx, "GET", p, nil, "", &meta); e == nil {
			found = true
			break
		}
	}
	if !found || meta.Issuer != issuer || !slices.Contains(meta.ChallengeMethods, "S256") {
		return zero, ErrOAuth
	}
	for _, p := range []string{meta.AuthorizationEndpoint, meta.TokenEndpoint} {
		if !safeURL(p, loop) {
			return zero, ErrOAuth
		}
	}
	if meta.RegistrationEndpoint != "" && !safeURL(meta.RegistrationEndpoint, loop) || !preRegistered(d) && meta.RegistrationEndpoint == "" {
		return zero, ErrOAuth
	}
	if meta.RevocationEndpoint != "" && !safeURL(meta.RevocationEndpoint, loop) {
		return zero, ErrOAuth
	}
	meta.Scopes = pr.Scopes
	meta.Resource = pr.Resource
	if len(d.OAuthScopes) > 0 {
		meta.Scopes = d.OAuthScopes
	}
	return meta, nil
}
func (m *Manager) Begin(ctx context.Context, hub string, d domain.MCPDefinition) (Login, error) {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if d.Validate(false) != nil || d.Transport != "http" || d.Auth != "oauth" {
		return Login{}, ErrOAuth
	}
	c := Credential{ClientID: d.ClientID}
	var credentials oauthClientState
	if preRegistered(d) {
		if d.ClientID == "" {
			return Login{}, ErrOAuthClient
		}
		saved, e := m.Store.Get(hub, d.Name)
		credentials, e = clientState(saved, e)
		if e != nil {
			return Login{}, e
		}
		if credentials.present && saved.Binding == Binding(d) {
			c.ClientSecret = saved.ClientSecret
		}
		if d.ClientSecretRequired && c.ClientSecret == "" {
			return Login{}, ErrOAuthClient
		}
	}
	meta, e := m.discover(ctx, d)
	if e != nil {
		return Login{}, e
	}
	c.TokenAuthMethod, e = tokenAuthMethod(meta.TokenAuth, c.ClientSecret != "")
	if e != nil {
		return Login{}, e
	}
	// Repeated login must release its previous fixed callback before rebinding.
	m.mu.Lock()
	for id, old := range m.flows {
		if old.hub == hub && old.definition.Name == d.Name {
			delete(m.flows, id)
			old.stop()
		}
	}
	m.mu.Unlock()
	ln, redirect, e := oauthListener(d.OAuthRedirectURI)
	if e != nil {
		return Login{}, ErrOAuth
	}
	var reg struct {
		ClientID   string `json:"client_id"`
		AuthMethod string `json:"token_endpoint_auth_method"`
	}
	if !preRegistered(d) {
		e = m.post(ctx, meta.RegistrationEndpoint, map[string]any{"client_name": "myco", "redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"}, &reg)
		if e != nil || reg.ClientID == "" || reg.AuthMethod != "" && reg.AuthMethod != "none" {
			ln.Close()
			return Login{}, ErrOAuth
		}
		c.ClientID = reg.ClientID
	}
	p := &pending{hub: hub, definition: d, verifier: nonce(), state: nonce(), client: c.ClientID, clientSecret: c.ClientSecret, tokenAuth: c.TokenAuthMethod, credentials: credentials, resource: meta.Resource, endpoint: meta.TokenEndpoint, revoke: meta.RevocationEndpoint, issuer: meta.Issuer, redirect: redirect, listener: ln, expires: m.now().Add(10 * time.Minute), done: make(chan struct{})}
	id := nonce()
	sum := sha256.Sum256([]byte(p.verifier))
	u, _ := url.Parse(meta.AuthorizationEndpoint)
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.client)
	q.Set("redirect_uri", redirect)
	q.Set("state", p.state)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
	q.Set("code_challenge_method", "S256")
	q.Set("resource", p.resource)
	if len(meta.Scopes) > 0 {
		q.Set("scope", strings.Join(meta.Scopes, " "))
	}
	u.RawQuery = q.Encode()
	p.server = &http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callback, _ := url.Parse(redirect)
		if r.URL.Path != callback.Path || r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		full := redirect + "?" + r.URL.RawQuery
		callCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if m.Complete(callCtx, id, full) != nil {
			http.Error(w, "Sign-in could not be completed. Return to myco and try again.", 400)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Signed in. You can close this window and return to myco.")
	})}
	m.mu.Lock()
	if m.flows == nil {
		m.flows = map[string]*pending{}
	}
	if len(m.flows) >= 64 {
		m.mu.Unlock()
		ln.Close()
		return Login{}, ErrOAuth
	}
	m.flows[id] = p
	m.mu.Unlock()
	go func() { _ = p.server.Serve(ln) }()
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		select {
		case <-p.done:
			return
		case <-timer.C:
		}
		m.mu.Lock()
		delete(m.flows, id)
		m.mu.Unlock()
		p.stop()
	}()
	return Login{FlowID: id, AuthorizationURL: u.String(), RedirectURI: redirect, ExpiresAt: p.expires}, nil
}
func (m *Manager) Complete(ctx context.Context, id, redirect string) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	m.mu.Lock()
	p := m.flows[id]
	if p == nil || !p.expires.After(m.now()) {
		m.mu.Unlock()
		return ErrOAuth
	}
	u, e := url.Parse(redirect)
	base, _ := url.Parse(p.redirect)
	if e != nil || u.User != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.Path != base.Path || u.Fragment != "" {
		m.mu.Unlock()
		return ErrOAuth
	}
	q := u.Query()
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(p.state)) != 1 || q.Get("code") == "" || len(q["code"]) != 1 || q.Get("error") != "" || len(q["iss"]) > 1 || q.Get("iss") != "" && q.Get("iss") != p.issuer {
		m.mu.Unlock()
		return ErrOAuth
	}
	delete(m.flows, id)
	m.mu.Unlock()
	defer p.stop()
	if preRegistered(p.definition) && !m.clientUnchanged(p.hub, p.definition.Name, p.credentials) {
		return ErrOAuth
	}
	client := Credential{ClientID: p.client, ClientSecret: p.clientSecret, TokenAuthMethod: p.tokenAuth}
	c, e := m.token(ctx, p.endpoint, url.Values{"grant_type": {"authorization_code"}, "client_id": {p.client}, "code": {q.Get("code")}, "redirect_uri": {p.redirect}, "code_verifier": {p.verifier}, "resource": {p.resource}}, client)
	if e != nil {
		return e
	}
	if preRegistered(p.definition) && !m.clientUnchanged(p.hub, p.definition.Name, p.credentials) {
		return ErrOAuth
	}
	c.Binding = Binding(p.definition)
	c.ClientID = p.client
	c.ClientSecret = p.clientSecret
	c.TokenAuthMethod = p.tokenAuth
	c.TokenEndpoint = p.endpoint
	c.RevocationEndpoint = p.revoke
	c.Resource = p.resource
	if m.Store.Set(p.hub, p.definition.Name, c) != nil {
		return ErrStore
	}
	m.changed(p.hub, Status{Name: p.definition.Name, Status: "ok"})
	return nil
}
func (m *Manager) token(ctx context.Context, endpoint string, values url.Values, client Credential) (Credential, error) {
	if clientTokenValues(values, client) != nil {
		return Credential{}, ErrOAuth
	}
	var out struct {
		OK      *bool       `json:"ok"`
		Access  string      `json:"access_token"`
		Refresh string      `json:"refresh_token"`
		Expires json.Number `json:"expires_in"`
		Type    string      `json:"token_type"`
	}
	if _, e := m.request(ctx, "POST", endpoint, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded", &out, client); e != nil || out.OK != nil && !*out.OK || out.Access == "" || !bearerTokenType(endpoint, out.Type) || strings.ContainsAny(out.Access, "\r\n\x00") {
		return Credential{}, ErrOAuth
	}
	c := Credential{AccessToken: out.Access, RefreshToken: out.Refresh}
	if out.Expires != "" {
		sec, e := out.Expires.Int64()
		if e != nil || sec <= 0 || sec > 365*24*3600 {
			return Credential{}, ErrOAuth
		}
		c.ExpiresAt = m.now().Add(time.Duration(sec) * time.Second)
	}
	return c, nil
}
func (m *Manager) refresh(ctx context.Context, hub string, d domain.MCPDefinition, c Credential) (Credential, error) {
	u, _ := url.Parse(d.URL)
	if c.RefreshToken == "" || c.ClientID == "" || !resourceMatches(d.URL, c.Resource) || !safeURL(c.TokenEndpoint, localURL(u)) {
		return Credential{}, ErrOAuth
	}
	previous, _ := clientState(c, nil)
	if preRegistered(d) && !m.clientUnchanged(hub, d.Name, previous) {
		return Credential{}, ErrOAuth
	}
	fresh, e := m.token(ctx, c.TokenEndpoint, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.RefreshToken}, "client_id": {c.ClientID}, "resource": {c.Resource}}, c)
	if e != nil {
		return Credential{}, ErrOAuth
	}
	if preRegistered(d) && !m.clientUnchanged(hub, d.Name, previous) {
		return Credential{}, ErrOAuth
	}
	c.AccessToken = fresh.AccessToken
	c.ExpiresAt = fresh.ExpiresAt
	if fresh.RefreshToken != "" {
		c.RefreshToken = fresh.RefreshToken
	}
	if m.Store.Set(hub, d.Name, c) != nil {
		return Credential{}, ErrStore
	}
	return c, nil
}
func (m *Manager) changed(hub string, st Status) {
	m.mu.Lock()
	fn := m.observers[hub]
	m.mu.Unlock()
	if fn != nil {
		fn(st)
	}
}
func (m *Manager) Logout(ctx context.Context, hub string, d domain.MCPDefinition) error {
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	c, e := m.Store.Get(hub, d.Name)
	// Delete first even when revocation is unavailable. Never revoke another definition's token.
	if m.Store.Delete(hub, d.Name) != nil {
		return ErrStore
	}
	m.mu.Lock()
	for id, p := range m.flows {
		if p.hub == hub && p.definition.Name == d.Name {
			delete(m.flows, id)
			p.stop()
		}
	}
	m.mu.Unlock()
	if e == nil && c.Binding == Binding(d) && c.RevocationEndpoint != "" {
		u, _ := url.Parse(d.URL)
		if safeURL(c.RevocationEndpoint, localURL(u)) {
			tok := c.RefreshToken
			if tok == "" {
				tok = c.AccessToken
			}
			values := url.Values{"token": {tok}, "client_id": {c.ClientID}}
			if clientTokenValues(values, c) == nil {
				_, _ = m.request(ctx, "POST", c.RevocationEndpoint, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded", nil, c)
			}
		}
	}
	status := "needs_sign_in"
	if d.Auth == "header" || d.Auth == "env" {
		status = "needs_key"
	}
	if d.Auth == "oauth" && d.ClientSecretRequired {
		status = "needs_key"
	}
	if d.Auth == "none" {
		status = "ok"
	}
	m.changed(hub, Status{Name: d.Name, Status: status})
	return nil
}

// CompleteFor binds a pasted redirect to its workspace, service and immutable definition.
func (m *Manager) CompleteFor(ctx context.Context, hub string, d domain.MCPDefinition, id, redirect string) error {
	m.mu.Lock()
	p := m.flows[id]
	valid := p != nil && p.hub == hub && Binding(p.definition) == Binding(d)
	m.mu.Unlock()
	if !valid {
		return ErrOAuth
	}
	return m.Complete(ctx, id, redirect)
}

// Observe reports only public status to the workspace owning the machine node.
func (m *Manager) Observe(hub string, fn func(Status)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.observers == nil {
		m.observers = map[string]func(Status){}
	}
	m.observers[hub] = fn
}
func (p *pending) stop() {
	p.stopOnce.Do(func() {
		if p.listener != nil {
			_ = p.listener.Close()
		}
		close(p.done)
		// Shutdown must not interrupt the callback response which triggered it.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = p.server.Shutdown(ctx)
		}()
	})
}
