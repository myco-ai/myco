package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestMCPOAuthPreRegisteredClient(t *testing.T) {
	for _, method := range []string{"client_secret_post", "client_secret_basic", "none"} {
		t.Run(method, func(t *testing.T) {
			const secret = "private-client-secret:+/ test"
			var origin, challenge, redirect string
			var registrations, tokens, revocations atomic.Int32
			var fail atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/mcp":
					w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource"`)
					w.WriteHeader(401)
				case "/.well-known/oauth-protected-resource":
					json.NewEncoder(w).Encode(map[string]any{"resource": origin, "authorization_servers": []string{origin}, "scopes_supported": []string{"public:read", "private:write"}})
				case "/.well-known/oauth-authorization-server":
					// No registration endpoint: pre-registered clients must not need one.
					json.NewEncoder(w).Encode(map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "revocation_endpoint": origin + "/revoke", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{method}})
				case "/register":
					registrations.Add(1)
					w.WriteHeader(400)
				case "/token", "/revoke":
					r.ParseForm()
					if r.URL.RawQuery != "" {
						t.Error("credentials sent in a URL")
					}
					id, provided := r.Form.Get("client_id"), r.Form.Get("client_secret")
					if method == "client_secret_basic" {
						var ok bool
						id, provided, ok = r.BasicAuth()
						id, _ = url.QueryUnescape(id)
						provided, _ = url.QueryUnescape(provided)
						if !ok || r.Form.Has("client_secret") || r.Form.Has("client_id") {
							t.Error("invalid basic client authentication")
						}
					}
					if id != "public-client" || method != "none" && provided != secret || method == "none" && provided != "" {
						t.Error("client authentication missing")
						w.WriteHeader(401)
						return
					}
					if r.URL.Path == "/revoke" {
						revocations.Add(1)
						fmt.Fprint(w, `{}`)
						return
					}
					if r.Form.Get("resource") != origin {
						t.Error("wrong protected-resource identifier")
					}
					if r.Form.Get("grant_type") == "authorization_code" {
						sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
						if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("redirect_uri") != redirect {
							t.Error("PKCE or callback mismatch")
						}
					} else if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "private-refresh" {
						t.Error("invalid refresh grant")
					}
					tokens.Add(1)
					if fail.Load() {
						w.WriteHeader(401)
						json.NewEncoder(w).Encode(map[string]string{"error": secret})
						return
					}
					fmt.Fprint(w, `{"access_token":"private-access","refresh_token":"private-refresh","expires_in":3600,"token_type":"Bearer"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			origin = server.URL
			d := domain.MCPDefinition{Name: "tracker", Transport: "http", URL: origin + "/mcp", Auth: "oauth", ClientID: "public-client", ClientIDRequired: true, ClientSecretRequired: method != "none", OAuthScopes: []string{"public:read"}}
			ln, fixed, err := oauthListener("")
			if err != nil {
				t.Fatal(err)
			}
			ln.Close()
			d.OAuthRedirectURI = fixed
			store := &memoryStore{}
			m := NewManager(store)
			ctx := context.Background()
			if method != "none" {
				if _, err := m.Begin(ctx, "hub", d); err != ErrOAuthClient {
					t.Fatal("missing local client secret accepted")
				}
				if err := m.SetOAuthClient("hub", d, secret); err != nil {
					t.Fatal(err)
				}
			}
			login, err := m.Begin(ctx, "hub", d)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Logout(ctx, "hub", d)
			previous := login
			login, err = m.Begin(ctx, "hub", d)
			if err != nil || login.RedirectURI != fixed {
				t.Fatal("same-service retry could not reuse registered callback")
			}
			if err := m.CompleteFor(ctx, "hub", d, previous.FlowID, previous.RedirectURI+"?code=old"); err == nil {
				t.Fatal("superseded sign-in remained active")
			}
			u, _ := url.Parse(login.AuthorizationURL)
			q := u.Query()
			challenge, redirect = q.Get("code_challenge"), q.Get("redirect_uri")
			if q.Get("client_id") != d.ClientID || q.Get("scope") != "public:read" || q.Get("resource") != origin || q.Get("code_challenge_method") != "S256" || challenge == "" || strings.Contains(login.AuthorizationURL, secret) {
				t.Fatal("invalid pre-registered authorization request")
			}
			callback := redirect + "?" + url.Values{"state": {q.Get("state")}, "code": {"one-use"}}.Encode()
			if method != "none" {
				// CLI/App and runner use separate managers over the same local store.
				other := NewManager(store)
				if err := other.SetOAuthClient("hub", d, "replacement-secret"); err != nil {
					t.Fatal(err)
				}
				if err := m.CompleteFor(ctx, "hub", d, login.FlowID, callback); err == nil || tokens.Load() != 0 {
					t.Fatal("old pending flow used replaced client credentials")
				}
				current, _ := store.Get("hub", d.Name)
				if current.ClientSecret != "replacement-secret" {
					t.Fatal("old flow overwrote replacement secret")
				}
				other.SetOAuthClient("hub", d, secret)
				login, err = m.Begin(ctx, "hub", d)
				if err != nil {
					t.Fatal(err)
				}
				u, _ = url.Parse(login.AuthorizationURL)
				q = u.Query()
				challenge, redirect = q.Get("code_challenge"), q.Get("redirect_uri")
				callback = redirect + "?" + url.Values{"state": {q.Get("state")}, "code": {"one-use"}}.Encode()
			}
			if err := m.CompleteFor(ctx, "hub", d, login.FlowID, callback); err != nil {
				t.Fatal(err)
			}
			servers, states := m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil)
			if len(servers) != 1 || states[0].Status != "ok" || tokens.Load() != 1 || registrations.Load() != 0 {
				t.Fatal("pre-registered client did not resolve")
			}
			args, _, err := CodexArgs(servers)
			if err != nil || strings.Contains(strings.Join(args, " "), secret) {
				t.Fatal("client secret in arguments")
			}
			file, clean, err := ClaudeFile(servers)
			if err != nil {
				t.Fatal(err)
			}
			defer clean()
			data, _ := os.ReadFile(file)
			public, _ := json.Marshal([]any{login, states, ACPServers(servers, true)})
			if strings.Contains(string(data)+string(public)+fmt.Sprintf("%v %#v", servers, Credential{ClientSecret: secret}), secret) {
				t.Fatal("OAuth client secret escaped local storage")
			}
			m.Now = func() time.Time { return time.Now().Add(58 * time.Minute) }
			if servers, _ := m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil); len(servers) != 1 || tokens.Load() != 2 {
				t.Fatal("confidential refresh failed")
			}
			fail.Store(true)
			m.Now = func() time.Time { return time.Now().Add(116 * time.Minute) }
			if servers, states := m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil); len(servers) != 0 || states[0].Status != "expired" {
				t.Fatal("failed refresh did not skip injection")
			}
			stored, _ := store.Get("hub", d.Name)
			if _, err := m.token(ctx, origin+"/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"private-refresh"}, "client_id": {d.ClientID}, "resource": {origin}}, stored); err == nil || strings.Contains(err.Error(), secret) {
				t.Fatal("remote error echoed the client secret")
			}
			if err := m.Logout(ctx, "hub", d); err != nil || revocations.Load() != 1 {
				t.Fatal("confidential logout failed")
			}
		})
	}
}

func TestMCPOAuthClientBindingAndCallback(t *testing.T) {
	d := domain.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth", ClientID: "public-client", ClientIDRequired: true, ClientSecretRequired: true}
	store := &memoryStore{}
	m := NewManager(store)
	ctx := context.Background()
	servers, states := m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil)
	if len(servers) != 0 || states[0].Status != "needs_key" {
		t.Fatal("missing client input not shown")
	}
	if err := m.SetOAuthClient("hub", d, "first-secret"); err != nil {
		t.Fatal(err)
	}
	if _, states = m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil); states[0].Status != "needs_sign_in" {
		t.Fatal("saving a client was mistaken for signing in")
	}
	c, _ := store.Get("hub", d.Name)
	c.AccessToken = "old-access"
	store.Set("hub", d.Name, c)
	m.SetOAuthClient("hub", d, "second-secret")
	c, _ = store.Get("hub", d.Name)
	if c.AccessToken != "" || c.ClientSecret != "second-secret" {
		t.Fatal("new secret retained old tokens")
	}
	d.ClientID = "another-client"
	if _, states = m.Resolve(ctx, "hub", []domain.MCPDefinition{d}, nil); states[0].Status != "needs_key" {
		t.Fatal("client credentials reused after changing client ID")
	}
	ln, redirect, err := oauthListener("")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = oauthListener(redirect); err == nil {
		t.Fatal("occupied registered callback silently changed ports")
	}
	ln.Close()
	ln, got, err := oauthListener(redirect)
	if err != nil || got != redirect {
		t.Fatal("registered callback was changed")
	}
	if ln != nil {
		ln.Close()
	}
}

type mcpOAuthRoundTripper func(*http.Request) (*http.Response, error)

func (f mcpOAuthRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMCPSlackMetadataAndUserToken(t *testing.T) {
	m := NewManager(&memoryStore{})
	m.HTTP.Transport = mcpOAuthRoundTripper(func(r *http.Request) (*http.Response, error) {
		body, status := "", 200
		switch r.URL.String() {
		case "https://mcp.slack.com/mcp":
			status = 401
		case "https://mcp.slack.com/.well-known/oauth-protected-resource":
			body = `{"resource":"https://mcp.slack.com","authorization_servers":["https://mcp.slack.com"],"scopes_supported":["search:read.public"]}`
		case "https://mcp.slack.com/.well-known/oauth-protected-resource/mcp":
			status = 404
		case "https://mcp.slack.com/.well-known/oauth-authorization-server":
			body = `{"issuer":"https://mcp.slack.com","authorization_endpoint":"https://slack.com/oauth/v2_user/authorize","token_endpoint":"https://slack.com/api/oauth.v2.user.access","token_endpoint_auth_methods_supported":["client_secret_post"],"code_challenge_methods_supported":["S256"]}`
		case "https://slack.com/api/oauth.v2.user.access":
			r.ParseForm()
			if r.Form.Get("client_secret") != "local-slack-secret" || r.Form.Get("resource") != "https://mcp.slack.com" || r.Form.Get("code_verifier") == "" {
				t.Error("Slack client authentication missing")
			}
			body = `{"ok":true,"access_token":"private-slack-access","token_type":"user"}`
		default:
			t.Error("unexpected OAuth endpoint")
			status = 404
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	d := domain.MCPDefinition{Name: "slack", Transport: "http", URL: "https://mcp.slack.com/mcp", Auth: "oauth", ClientID: "example-client", ClientSecretRequired: true, OAuthScopes: []string{"search:read.public"}}
	m.SetOAuthClient("hub", d, "local-slack-secret")
	login, err := m.Begin(context.Background(), "hub", d)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Logout(context.Background(), "hub", d)
	u, _ := url.Parse(login.AuthorizationURL)
	if err := m.CompleteFor(context.Background(), "hub", d, login.FlowID, login.RedirectURI+"?"+url.Values{"state": {u.Query().Get("state")}, "code": {"one-use"}}.Encode()); err != nil {
		t.Fatal(err)
	}
	servers, _ := m.Resolve(context.Background(), "hub", []domain.MCPDefinition{d}, nil)
	if len(servers) != 1 || servers[0].Headers["Authorization"] != "Bearer private-slack-access" {
		t.Fatal("Slack user access token not resolved")
	}
	if bearerTokenType("https://other.example/token", "user") || bearerTokenType("https://slack.com:443/api/oauth.v2.user.access", "user") {
		t.Fatal("Slack-specific token exception applied elsewhere")
	}
	for _, resource := range []string{"https://other.example", "https://mcp.slack.com/mcp-other", "https://mcp.slack.com/?secret=x"} {
		if resourceMatches(d.URL, resource) {
			t.Fatal("unrelated resource accepted")
		}
	}
}
