package console_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/mcp"
)

func TestManagedMCPDefinitionsThroughApp(t *testing.T) {
	r := newRig(t)
	code, hub, raw := r.do(http.MethodPost, "/app/hubs", map[string]string{"name": "Test", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != http.StatusCreated {
		t.Fatalf("add hub: %d %s", code, raw)
	}
	base := "/app/hubs/" + hub["id"].(string)
	code, _, raw = r.do(http.MethodPut, base+"/mcp/servers", api.MCPDefinition{
		Name: "tracker", Title: "Tracker", Transport: "http", Auth: "oauth", URL: "https://tools.example.com/mcp",
	})
	if code != http.StatusOK {
		t.Fatalf("put MCP server: %d %s", code, raw)
	}
	var defs api.MCPDefinitions
	_, _, raw = r.do(http.MethodGet, base+"/mcp/servers", nil)
	if err := json.Unmarshal(raw, &defs); err != nil || len(defs.Servers) != 1 || defs.Servers[0].Name != "tracker" {
		t.Fatalf("get MCP definitions: %v %s", err, raw)
	}
	code, _, raw = r.do(http.MethodPost, base+"/projects", map[string]string{"name": "website"})
	if code != http.StatusCreated {
		t.Fatalf("create project: %d %s", code, raw)
	}
	disabled := false
	code, _, raw = r.do(http.MethodPut, base+"/projects/website/mcp", api.ProjectMCP{"tracker": {Enabled: &disabled}})
	if code != http.StatusOK {
		t.Fatalf("put project MCP: %d %s", code, raw)
	}
	code, _, raw = r.do(http.MethodGet, base+"/projects/website/mcp", nil)
	var settings api.ProjectMCP
	if err := json.Unmarshal(raw, &settings); err != nil || code != http.StatusOK || settings["tracker"].IsEnabled() {
		t.Fatalf("get project MCP: %d %v %s", code, err, raw)
	}
	code, _, raw = r.do(http.MethodDelete, base+"/mcp/servers/tracker", nil)
	if code != http.StatusNoContent {
		t.Fatalf("delete MCP definition: %d %s", code, raw)
	}
	_, _, raw = r.do(http.MethodGet, base+"/mcp/servers", nil)
	if err := json.Unmarshal(raw, &defs); err != nil || len(defs.Servers) != 0 {
		t.Fatalf("deleted definition remains: %v %s", err, raw)
	}
}

func TestManagedMCPDeletePreservesHubErrors(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodGet && req.URL.Path == "/v1/console/me" {
					json.NewEncoder(w).Encode(api.Whoami{})
					return
				}
				calls++
				if req.Method != http.MethodDelete || req.URL.Path != "/v1/mcp/servers/tracker" || req.Header.Get("Authorization") != "Bearer myco_console_test" {
					t.Error("delete was not forwarded with the selected member's credentials")
				}
				code := "not_found"
				if status == http.StatusForbidden {
					code = "permission_denied"
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				json.NewEncoder(w).Encode(map[string]any{"error": code, "message": "Hub refused deletion", "retryable": false})
			}))
			t.Cleanup(upstream.Close)
			r := newRig(t)
			h, err := console.NewStore(r.store).Add("Test", upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			r.secrets.m[h.ID] = "myco_console_test"
			got, body, raw := r.do(http.MethodDelete, "/app/hubs/"+h.ID+"/mcp/servers/tracker", nil)
			wantCode := "not_found"
			if status == http.StatusForbidden {
				wantCode = "permission_denied"
			}
			if got != status || body["error"] != wantCode || body["message"] != "Hub refused deletion" || calls != 1 {
				t.Fatalf("Hub error changed: %d %s (calls: %d)", got, raw, calls)
			}
		})
	}
}

func TestManagedMCPUnsupportedHubReturns404(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	r := newRig(t)
	h, err := console.NewStore(r.store).Add("Old hub", old.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.secrets.m[h.ID] = "myco_console_test"
	for _, path := range []string{"/mcp/servers", "/projects/website/mcp"} {
		code, _, raw := r.do(http.MethodGet, "/app/hubs/"+h.ID+path, nil)
		if code != http.StatusNotFound {
			t.Fatalf("old hub on %s: %d %s", path, code, raw)
		}
	}
}

func TestManagedMCPKeyRequiresTheLocalMachine(t *testing.T) {
	r := newRig(t)
	code, hub, raw := r.do(http.MethodPost, "/app/hubs", map[string]string{"name": "Test", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != http.StatusCreated {
		t.Fatalf("add hub: %d %s", code, raw)
	}
	code, _, _ = r.do(http.MethodPost, "/app/hubs/"+hub["id"].(string)+"/machines/m_remote/mcp/key",
		map[string]string{"name": "tracker", "header_value": "Bearer demo-only"})
	if code != http.StatusForbidden {
		t.Fatalf("remote key write: HTTP %d, want 403", code)
	}
}

func TestManagedMCPLocalKeyStaysOnTheSelectedComputer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux file store in an isolated home")
	}
	definition := api.MCPDefinition{
		Name: "tracker", Transport: "http", Auth: "header", Header: "Authorization",
		URL: "https://tools.example.com/mcp",
	}
	oauth := api.MCPDefinition{
		Name: "slack", Transport: "http", Auth: "oauth", URL: "https://mcp.slack.com/mcp",
		ClientID: "fixture-client", ClientSecretRequired: true,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(api.MachineList{Machines: []api.Machine{
			{ID: "m_here", Node: "demo-machine", OwnerID: "mem_demo"},
			{ID: "m_remote", Node: "remote-machine", OwnerID: "mem_demo"},
		}})
	})
	mux.HandleFunc("GET /v1/console/me", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(api.Whoami{Member: &api.Member{ID: "mem_demo"}})
	})
	mux.HandleFunc("GET /v1/mcp/servers", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(api.MCPDefinitions{Servers: []api.MCPDefinition{definition, oauth}})
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("local credential save sent a write to the Hub")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	home := t.TempDir()
	if err := config.SaveMachine(filepath.Join(home, ".myco", "config.yaml"), &config.Machine{
		MachineHub: config.MachineHub{Hub: upstream.URL, NamePrefix: "demo-"},
	}); err != nil {
		t.Fatal(err)
	}
	store := console.NewStore(filepath.Join(home, "hubs.json"))
	hub, err := store.Add("Test", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	secrets := &memSecrets{m: map[string]string{hub.ID: "myco_console_test"}}
	backend := &console.Backend{Store: store, Secrets: secrets, Local: &console.Local{Home: home}}
	app := httptest.NewServer(backend.Handler())
	t.Cleanup(app.Close)
	r := &rig{t: t, app: app}
	path := "/app/hubs/" + hub.ID + "/machines/"
	const value = "Bearer demo-only"
	body := map[string]string{"name": definition.Name, "header_value": value}
	code, _, _ := r.do(http.MethodPost, path+"m_remote/mcp/key", body)
	if code != http.StatusForbidden {
		t.Fatalf("remote machine accepted a local key: HTTP %d", code)
	}
	code, _, _ = r.do(http.MethodPost, path+"m_here/mcp/key", body)
	if code != http.StatusNoContent {
		t.Fatalf("local machine key write failed: HTTP %d", code)
	}
	stored, err := mcp.DefaultStore(home).Get(upstream.URL, definition.Name)
	if err != nil || stored.Header != value || stored.Binding != mcp.Binding(definition) {
		t.Fatal("missing or unbound local key", err)
	}
	secret := map[string]string{"name": oauth.Name, "client_secret": "fixture-only-secret"}
	code, _, _ = r.do(http.MethodPost, path+"m_remote/mcp/key", secret)
	if code != http.StatusForbidden {
		t.Fatalf("remote machine accepted an OAuth client secret: HTTP %d", code)
	}
	secret["header_value"] = value
	code, _, _ = r.do(http.MethodPost, path+"m_here/mcp/key", secret)
	if code != http.StatusConflict {
		t.Fatalf("mixed credentials accepted: HTTP %d", code)
	}
	delete(secret, "header_value")
	code, _, _ = r.do(http.MethodPost, path+"m_here/mcp/key", secret)
	if code != http.StatusNoContent {
		t.Fatalf("local OAuth client secret write failed: HTTP %d", code)
	}
	stored, err = mcp.DefaultStore(home).Get(upstream.URL, oauth.Name)
	if err != nil || stored.Binding != mcp.Binding(oauth) || stored.ClientID != oauth.ClientID || stored.ClientSecret != secret["client_secret"] {
		t.Fatal("missing or unbound local OAuth client secret", err)
	}
}
