package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/myco-ai/myco/internal/domain"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string]Credential
}

func (s *memoryStore) Get(h, n string) (Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[h+":"+n]
	if !ok {
		return v, ErrMissing
	}
	return v, nil
}
func (s *memoryStore) Set(h, n string, c Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = map[string]Credential{}
	}
	s.values[h+":"+n] = c
	return nil
}
func (s *memoryStore) Delete(h, n string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, h+":"+n)
	return nil
}
func httpDef(name string) domain.MCPDefinition {
	return domain.MCPDefinition{Name: name, Transport: "http", URL: "https://example.com/mcp", Auth: "none"}
}

func TestMCPResolveOverridesCredentialsAndCollisions(t *testing.T) {
	off := false
	a, b, c := httpDef("alpha"), httpDef("beta"), httpDef("gamma")
	b.Auth = "header"
	b.Header = "X-Key"
	c.Auth = "oauth"
	store := &memoryStore{}
	m := NewManager(store)
	defs := Effective([]domain.MCPDefinition{a, b, c}, map[string]domain.MCPDefinition{"alpha": {Enabled: &off}, "delta": httpDef("delta")})
	servers, states := m.Resolve(context.Background(), "hub", defs, map[string]bool{"delta": true})
	if len(servers) != 0 || len(states) != 3 || states[0].Status != "needs_key" || states[2].Status != "needs_sign_in" || states[1].Reason != "agent_config_wins" {
		t.Fatalf("unexpected resolution: %v", states)
	}
	_ = store.Set("hub", "beta", Credential{Binding: Binding(b), Header: "private-header"})
	servers, states = m.Resolve(context.Background(), "hub", []domain.MCPDefinition{b}, nil)
	if len(servers) != 1 || states[0].Status != "ok" || servers[0].Headers["X-Key"] != "private-header" {
		t.Fatal("key not resolved")
	}
	b.URL = "https://other.example/mcp"
	servers, states = m.Resolve(context.Background(), "hub", []domain.MCPDefinition{b}, nil)
	if len(servers) != 0 || states[0].Status != "needs_key" {
		t.Fatal("changed destination reused key")
	}
	if strings.Contains(fmt.Sprintf("%v %#v", servers, Credential{AccessToken: "private-access"}), "private-access") {
		t.Fatal("credential formatting leak")
	}
}

func TestMCPExactInjectionAndNoSecretsInArgv(t *testing.T) {
	a := httpDef("alpha")
	a.Auth = "oauth"
	b := domain.MCPDefinition{Name: "local", Transport: "stdio", Command: "example-mcp", Args: []string{"--stdio"}, Auth: "env", Env: []string{"DEMO_KEY"}}
	servers := []Server{{Definition: a, Headers: map[string]string{"Authorization": "Bearer private-access", "X-Api-Key": "private-custom"}}, {Definition: b, Env: map[string]string{"DEMO_KEY": "private-env"}}}
	path, clean, e := ClaudeFile(servers)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("overlay permissions")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var overlay map[string]map[string]map[string]any
	if json.Unmarshal(raw, &overlay) != nil || overlay["mcpServers"]["alpha"]["type"] != "http" || overlay["mcpServers"]["local"]["command"] != "example-mcp" {
		t.Fatal("overlay shape")
	}
	clean()
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("overlay not removed")
	}
	args, env, e := CodexArgs(servers)
	if e != nil {
		t.Fatal(e)
	}
	want := []string{"-c", `mcp_servers.alpha.url="https://example.com/mcp"`, "-c", `mcp_servers.alpha.bearer_token_env_var="` + envPrefix("alpha") + `_TOKEN"`, "-c", `mcp_servers.alpha.env_http_headers={"X-Api-Key"="` + envPrefix("alpha") + `_HEADER_1"}`, "-c", `mcp_servers.local.command="example-mcp"`, "-c", `mcp_servers.local.args=["--stdio"]`, "-c", `mcp_servers.local.env_vars=["DEMO_KEY"]`}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("unexpected arguments: %v", args)
	}
	// Codex parses only the RHS as TOML. The entire custom-header map must be
	// one RHS; quoted dotted override keys would produce literal quote characters.
	var headers struct {
		Value map[string]string `toml:"value"`
	}
	_, rhs, _ := strings.Cut(args[5], "=")
	if _, e := toml.Decode("value="+rhs, &headers); e != nil || headers.Value["X-Api-Key"] != envPrefix("alpha")+"_HEADER_1" {
		t.Fatal("custom header TOML cannot be consumed by Codex")
	}
	for _, secret := range []string{"private-access", "private-custom", "private-env"} {
		if strings.Contains(strings.Join(args, " "), secret) || !strings.Contains(strings.Join(env, "\n"), secret) {
			t.Fatal("secret placement")
		}
	}
	if len(ACPServers(servers, false)) != 1 || len(ACPServers(servers, true)) != 2 {
		t.Fatal("ACP HTTP capability ignored")
	}
	raw, _ = json.Marshal(ACPServers(servers, true))
	if !strings.Contains(string(raw), `"type":"http"`) || !strings.Contains(string(raw), `"value":"Bearer private-access"`) {
		t.Fatal("ACP protocol shape")
	}
}

func TestMCPOAuthFakeServerPKCERefreshAndExpiredSkip(t *testing.T) {
	var issuer, resource string
	var challenge, redirect string
	var tokenCalls, revokeCalls atomic.Int32
	var failRefresh atomic.Bool
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "registration_endpoint": issuer + "/register", "revocation_endpoint": issuer + "/revoke", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}})
		case "/register":
			var reg struct {
				Redirects []string `json:"redirect_uris"`
				Auth      string   `json:"token_endpoint_auth_method"`
			}
			if json.NewDecoder(r.Body).Decode(&reg) != nil || len(reg.Redirects) != 1 || reg.Auth != "none" {
				t.Error("bad public registration")
				w.WriteHeader(400)
				return
			}
			redirect = reg.Redirects[0]
			fmt.Fprint(w, `{"client_id":"demo-client","token_endpoint_auth_method":"none"}`)
		case "/authorize":
			q := r.URL.Query()
			challenge = q.Get("code_challenge")
			if q.Get("code_challenge_method") != "S256" || q.Get("resource") != resource || q.Get("scope") != "issues:read" {
				t.Error("bad authorization request")
			}
			u, _ := url.Parse(q.Get("redirect_uri"))
			v := u.Query()
			v.Set("state", q.Get("state"))
			v.Set("code", "one-use-code")
			v.Set("iss", issuer)
			u.RawQuery = v.Encode()
			http.Redirect(w, r, u.String(), 302)
		case "/token":
			r.ParseForm()
			if r.Form.Get("client_id") != "demo-client" || r.Form.Get("resource") != resource {
				t.Error("token not resource bound")
				w.WriteHeader(400)
				return
			}
			if r.Form.Get("grant_type") == "authorization_code" {
				sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("redirect_uri") != redirect || r.Form.Get("code") != "one-use-code" {
					t.Error("PKCE mismatch")
					w.WriteHeader(400)
					return
				}
			} else if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "private-refresh" {
				t.Error("bad refresh")
				w.WriteHeader(400)
				return
			}
			tokenCalls.Add(1)
			if failRefresh.Load() {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"private-refresh"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"private-access","refresh_token":"private-refresh","expires_in":3600,"token_type":"Bearer"}`)
		case "/revoke":
			revokeCalls.Add(1)
			fmt.Fprint(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer as.Close()
	issuer = as.URL
	methods := []string{}
	var methodsMu sync.Mutex
	rs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/oauth-protected-resource/mcp" {
			json.NewEncoder(w).Encode(map[string]any{"resource": resource, "authorization_servers": []string{issuer}, "scopes_supported": []string{"issues:read"}})
			return
		}
		if r.Header.Get("Authorization") != "Bearer private-access" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+strings.TrimSuffix(resource, "/mcp")+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(401)
			return
		}
		var q struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		methodsMu.Lock()
		methods = append(methods, q.Method)
		methodsMu.Unlock()
		if q.ID == 0 {
			w.WriteHeader(202)
			return
		}
		result := any(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}})
		if q.Method == "tools/list" {
			result = map[string]any{"tools": []any{map[string]string{"name": "read_issue"}}}
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": result})
	}))
	defer rs.Close()
	resource = rs.URL + "/mcp"
	d := domain.MCPDefinition{Name: "tracker", Transport: "http", URL: resource, Auth: "oauth"}
	store := &memoryStore{}
	m := NewManager(store)
	ctx := context.Background()
	login, e := m.Begin(ctx, "hub", d)
	if e != nil {
		t.Fatal(e)
	}
	// Browser flow follows the local loopback callback all the way to a response.
	response, e := http.Get(login.AuthorizationURL)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("callback failed", response.StatusCode)
	}
	if e = m.Complete(ctx, login.FlowID, redirect+"?code=replayed"); e == nil {
		t.Fatal("state replay accepted")
	}
	servers, states := m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil)
	if len(servers) != 1 || states[0].Status != "ok" {
		t.Fatal("not signed in")
	}
	count, e := m.Test(ctx, servers[0])
	if e != nil || count != 1 {
		t.Fatal(count, e)
	}
	methodsMu.Lock()
	if !reflect.DeepEqual(methods, []string{"initialize", "notifications/initialized", "tools/list"}) {
		t.Fatal(methods)
	}
	methodsMu.Unlock()
	c, _ := store.Get("hub", d.Name)
	if c.RefreshToken != "private-refresh" {
		t.Fatal("missing private refresh")
	}
	c.ExpiresAt = time.Now().Add(time.Minute)
	store.Set("hub", d.Name, c)
	servers, states = m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil)
	if len(servers) != 1 || tokenCalls.Load() != 2 {
		t.Fatal("refresh not performed", states)
	}
	c, _ = store.Get("hub", d.Name)
	c.ExpiresAt = time.Now().Add(-time.Minute)
	store.Set("hub", d.Name, c)
	failRefresh.Store(true)
	servers, states = m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil)
	if len(servers) != 0 || states[0].Status != "expired" {
		t.Fatal("expired injected", states)
	}
	if m.Logout(ctx, "hub", d) != nil || revokeCalls.Load() != 1 {
		t.Fatal("logout failed")
	}
	if _, e = store.Get("hub", d.Name); e != ErrMissing {
		t.Fatal("logout retained token")
	}
	// Pasted redirect can only complete the matching workspace/definition.
	failRefresh.Store(false)
	login, e = m.Begin(ctx, "hub", d)
	if e != nil {
		t.Fatal(e)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e = browser.Get(login.AuthorizationURL)
	if e != nil {
		t.Fatal(e)
	}
	paste := response.Header.Get("Location")
	response.Body.Close()
	if m.CompleteFor(ctx, "other-hub", d, login.FlowID, paste) == nil {
		t.Fatal("cross-workspace completion")
	}
	bad, _ := url.Parse(paste)
	v := bad.Query()
	v.Set("state", "wrong")
	bad.RawQuery = v.Encode()
	if m.Complete(ctx, login.FlowID, bad.String()) == nil {
		t.Fatal("bad state accepted")
	}
	if m.CompleteFor(ctx, "hub", d, login.FlowID, paste) != nil {
		t.Fatal("paste failed")
	}
	if m.CompleteFor(ctx, "hub", d, login.FlowID, paste) == nil {
		t.Fatal("paste replay accepted")
	}
	m.Logout(ctx, "hub", d)
	login, e = m.Begin(ctx, "hub", d)
	if e != nil {
		t.Fatal(e)
	}
	m.Now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if m.Complete(ctx, login.FlowID, paste) == nil {
		t.Fatal("expired state accepted")
	}
	m.Logout(ctx, "hub", d)
}

func TestMCPCodexRejectsConflictingEnvironmentValues(t *testing.T) {
	servers := []Server{{Definition: domain.MCPDefinition{Name: "one", Transport: "stdio", Command: "example-mcp"}, Env: map[string]string{"TOKEN": "private-one"}}, {Definition: domain.MCPDefinition{Name: "two", Transport: "stdio", Command: "example-mcp"}, Env: map[string]string{"token": "private-two"}}}
	args, env, err := CodexArgs(servers)
	if err == nil || args != nil || env != nil || strings.Contains(err.Error(), "private-") {
		t.Fatal("conflicting credentials were exposed or merged")
	}
}
