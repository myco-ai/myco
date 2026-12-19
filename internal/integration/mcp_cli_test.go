package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnifiedMCPCLIAndMachineEndToEnd(t *testing.T) {
	home := isolatedHome(t)
	// This scenario uses the in-process myco CLI and an HTTP MCP server,
	// not installed model CLIs. Keep background startup probes in the
	// fixture instead of launching the developer's real CLI installers.
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	user := newCLI(t, h, filepath.Join(home, "user.yaml"))
	user.must(ctx, "agent", "register", "--name", "owner-agent")
	methods := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		methods <- in.Method
		w.Header().Set("Content-Type", "application/json")
		if in.ID == 0 {
			w.WriteHeader(202)
			return
		}
		out := `{"protocolVersion":"2025-06-18","capabilities":{}}`
		if in.Method == "tools/list" {
			out = `{"tools":[{"name":"read"},{"name":"search"}]}`
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, in.ID, out)
	}))
	defer server.Close()
	d := api.MCPDefinition{Name: "tracker", Transport: "http", URL: server.URL + "/mcp", Auth: "none"}
	raw, _ := json.Marshal(d)
	file := filepath.Join(home, "definition.json")
	os.WriteFile(file, raw, 0600)
	if code, _, errout := user.run(ctx, "mcp", "add", "--file", file, "--dry-run"); code != 10 {
		t.Fatal(code, errout)
	}
	if list, _ := h.admin().MCPServers(ctx); len(list.Servers) != 0 {
		t.Fatal("dry-run wrote")
	}
	user.must(ctx, "mcp", "add", "--file", file)
	if out := user.must(ctx, "mcp", "list"); !strings.Contains(out, "tracker") {
		t.Fatal("missing definition")
	}
	if _, e := h.admin().CreateProject(ctx, api.CreateProjectRequest{Name: "demo", Visibility: "members"}); e != nil {
		t.Fatal(e)
	}
	user.must(ctx, "mcp", "disable", "tracker", "--project", "demo", "--admin-token-file", writeAdminToken(t, home))
	over, e := h.admin().ProjectMCP(ctx, "demo")
	if e != nil || over["tracker"].Enabled == nil || *over["tracker"].Enabled {
		t.Fatal("project switch failed")
	}
	user.must(ctx, "mcp", "enable", "tracker", "--project", "demo", "--admin-token-file", writeAdminToken(t, home))
	link, e := h.admin().CreateEnrollment(ctx, api.CreateEnrollmentRequest{Kind: "link", MaxUses: 1, TTLSeconds: 3600}, false)
	if e != nil {
		t.Fatal(e)
	}
	box := newCLI(t, h, filepath.Join(home, ".myco", "config.yaml"))
	delete(box.env, "MYCO_ADMIN_TOKEN")
	delete(box.env, "MYCO_HUB")
	box.must(ctx, "machine", "join", "--link", link.JoinURL, "--machine", "box", "--no-service")
	rctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); box.run(rctx, "runner", "start", "--all", "--log-level", "error") }()
	defer func() { stop(); <-done }()
	machineID := ""
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		machines, err := h.admin().Machines(ctx)
		if err == nil {
			for _, machine := range machines {
				if !machine.Legacy && machine.Node != "" && machine.CanSpawn {
					machineID = machine.ID
					break
				}
			}
			if machineID != "" {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("runner did not report machine")
		case <-time.After(25 * time.Millisecond):
		}
	}
	if machineID == "" {
		t.Fatal("runner did not report machine")
	}
	// Real machine-node RPC and CLI projection; no model or tool invocation.
	out := user.must(ctx, "mcp", "test", "tracker", "--machine", machineID)
	var result api.MCPMachineResult
	if json.Unmarshal([]byte(out), &result) != nil || result.Status != "ok" || result.ToolsCount != 2 {
		t.Fatal("machine MCP test failed", out)
	}
	for _, want := range []string{"initialize", "notifications/initialized", "tools/list"} {
		select {
		case got := <-methods:
			if got != want {
				t.Fatal("unexpected method", got)
			}
		case <-ctx.Done():
			t.Fatal("MCP request missing")
		}
	}
	peer := h.client(h.register(api.RegisterRequest{Name: "peer"}))
	if _, err := peer.MachineMCP(ctx, machineID); err == nil {
		t.Fatal("peer inspected private machine MCP status")
	}
	if err := peer.ReportMCPStatus(ctx, []api.MCPConnectionStatus{{Name: "tracker", Status: "private-value"}}); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("invalid status accepted or echoed")
	}
	out = user.must(ctx, "mcp", "list", "--machine", machineID)
	if !strings.Contains(out, `"status": "ok"`) {
		t.Fatal("status not reported", out)
	}
	user.must(ctx, "mcp", "remove", "tracker")
	list, e := h.admin().MCPServers(ctx)
	if e != nil || len(list.Servers) != 0 {
		t.Fatal("remove failed")
	}
	schema := user.must(ctx, "schema", "--all")
	if !strings.Contains(schema, "myco mcp login") || !strings.Contains(schema, "redirect-file") {
		t.Fatal("MCP schema missing")
	}
}
func TestUnifiedMCPCliOldHub404AndNoSecrets(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	h := &hub{url: old.URL}
	c := newCLI(t, h, filepath.Join(t.TempDir(), "cfg.yaml"))
	out := c.must(context.Background(), "mcp", "list")
	if !strings.Contains(out, `"servers": []`) {
		t.Fatal(out)
	}
	if code, out, errout := c.run(context.Background(), "mcp", "add", "--file", "missing"); code != 2 || strings.Contains(out+errout, "private-access") {
		t.Fatal("bad structured input error", code, out, errout)
	}
}

func writeAdminToken(t *testing.T, home string) string {
	t.Helper()
	p := filepath.Join(home, "admin-token")
	if e := os.WriteFile(p, []byte(adminToken), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
