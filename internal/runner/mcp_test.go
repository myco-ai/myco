package runner

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"os"
	"path/filepath"
	"testing"
)

type mcpTestHub struct {
	*fakeHub
	defs   []api.MCPDefinition
	over   api.ProjectMCP
	reads  int
	states []api.MCPConnectionStatus
}

func (h *mcpTestHub) MCPServers(context.Context) (*api.MCPDefinitions, error) {
	h.reads++
	return &api.MCPDefinitions{Servers: h.defs}, nil
}
func (h *mcpTestHub) ProjectMCP(context.Context, string) (api.ProjectMCP, error) { return h.over, nil }
func (h *mcpTestHub) ReportMCPStatus(_ context.Context, v []api.MCPConnectionStatus) error {
	h.states = v
	return nil
}

type mcpHarness struct{ fakeHarness }

func (mcpHarness) UnifiedMCP()  {}
func (mcpHarness) Name() string { return "claude" }
func TestUnifiedMCPPerTurnResolutionAndOwnConfigWins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if e := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"own":{"url":"https://own.example/mcp","headers":{"Authorization":"private-config"}}}}`), 0600); e != nil {
		t.Fatal(e)
	}
	hub := &mcpTestHub{fakeHub: newFakeHub(), defs: []api.MCPDefinition{{Name: "own", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}, {Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}, {Name: "locked", Transport: "http", URL: "https://example.com/mcp", Auth: "header", Header: "X-Key"}}}
	// auth=none and own-config collision must never consult a real native store.
	manager := mcp.NewManager(noMCPKeys{})
	r := New(hub, mcpHarness{}, NewMemorySessions(), nil, Options{MCP: manager, HubURL: "https://hub.example"}, quiet())
	var events []harness.Event
	req := harness.Request{Workdir: t.TempDir(), OnEvent: func(e harness.Event) { events = append(events, e) }}
	r.resolveMCP(context.Background(), &req, "demo")
	if len(req.MCP) != 1 || req.MCP[0].Definition.Name != "tracker" || len(events) != 1 {
		t.Fatal("wrong per-turn resolution")
	}
	var own bool
	for _, st := range hub.states {
		if st.Name == "own" && st.Reason == "agent_config_wins" {
			own = true
		}
	}
	if !own {
		t.Fatal("own collision missing")
	}
	off := false
	hub.over = api.ProjectMCP{"tracker": {Enabled: &off}}
	req.MCP = nil
	r.resolveMCP(context.Background(), &req, "demo")
	if len(req.MCP) != 0 || hub.reads != 2 {
		t.Fatal("project disable cached")
	}
}

type noMCPKeys struct{}

func (noMCPKeys) Get(string, string) (mcp.Credential, error) { return mcp.Credential{}, mcp.ErrMissing }
func (noMCPKeys) Set(string, string, mcp.Credential) error   { return mcp.ErrStore }
func (noMCPKeys) Delete(string, string) error                { return nil }

func TestUnifiedMCPTemplateNamedLikeCLISkipped(t *testing.T) {
	hub := &mcpTestHub{fakeHub: newFakeHub(), defs: []api.MCPDefinition{{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}}}
	r := New(hub, namedTemplate{}, NewMemorySessions(), nil, Options{MCP: mcp.NewManager(noMCPKeys{})}, quiet())
	req := harness.Request{}
	r.resolveMCP(context.Background(), &req, "")
	if len(req.MCP) != 0 || len(hub.states) != 1 || hub.states[0].Reason != "unsupported" {
		t.Fatal("unsupported template presented as usable MCP")
	}
}

type namedTemplate struct{ fakeHarness }

func (namedTemplate) Name() string { return "gemini" }
