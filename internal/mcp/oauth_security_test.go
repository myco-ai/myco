package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestMCPOAuthRejectsUnsafeMetadataBeforeRegistration(t *testing.T) {
	for _, tc := range []string{"no_s256", "wrong_issuer", "unsafe_token", "confidential_client"} {
		t.Run(tc, func(t *testing.T) {
			var origin string
			var registrations atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/mcp":
					w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource"`)
					w.WriteHeader(401)
				case "/.well-known/oauth-protected-resource":
					json.NewEncoder(w).Encode(map[string]any{"resource": origin + "/mcp", "authorization_servers": []string{origin}})
				case "/.well-known/oauth-authorization-server":
					v := map[string]any{"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token", "registration_endpoint": origin + "/register", "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}
					switch tc {
					case "no_s256":
						v["code_challenge_methods_supported"] = []string{"plain"}
					case "wrong_issuer":
						v["issuer"] = "https://other.example"
					case "unsafe_token":
						v["token_endpoint"] = "http://other.example/token"
					case "confidential_client":
						v["token_endpoint_auth_methods_supported"] = []string{"client_secret_basic"}
					}
					json.NewEncoder(w).Encode(v)
				case "/register":
					registrations.Add(1)
					w.WriteHeader(500)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			origin = srv.URL
			m := NewManager(&memoryStore{})
			_, err := m.Begin(context.Background(), "hub", domain.MCPDefinition{Name: "tracker", Transport: "http", URL: origin + "/mcp", Auth: "oauth"})
			if err != ErrOAuth || registrations.Load() != 0 {
				t.Fatal("unsafe metadata used for registration")
			}
		})
	}
}

func TestMCPTestDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	var forwarded atomic.Int32
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded.Add(1); w.WriteHeader(500) }))
	defer trap.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-access" {
			t.Error("missing source credential")
		}
		http.Redirect(w, r, trap.URL, 307)
	}))
	defer source.Close()
	m := NewManager(&memoryStore{})
	_, err := m.Test(context.Background(), Server{Definition: domain.MCPDefinition{Name: "tracker", Transport: "http", URL: source.URL, Auth: "oauth"}, Headers: map[string]string{"Authorization": "Bearer private-access"}})
	if err != ErrTest || forwarded.Load() != 0 || strings.Contains(err.Error(), "private-access") {
		t.Fatal("unsafe redirect or error")
	}
}
