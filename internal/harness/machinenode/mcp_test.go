package machinenode

import (
	"context"
	"errors"
	"github.com/myco-ai/myco/internal/api"
	"strings"
	"testing"
)

func TestUnifiedMCPMachineNodeOwnerOnlyAndNoErrorSecrets(t *testing.T) {
	r := newRig(t)
	calls := 0
	r.node.Deps.MCP = func(_ context.Context, d api.MCPDefinition, in api.MCPMachineRequest) (*api.MCPMachineResult, error) {
		calls++
		return &api.MCPMachineResult{Name: d.Name, Status: "ok", ToolsCount: 3}, nil
	}
	d := api.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}
	req := api.SpawnRequest{CLI: api.MCPCLI, MCPDefinition: &d, MCP: &api.MCPMachineRequest{Name: d.Name, Action: "test"}}
	if result := r.run(t, "lead", req); !result.Denied || calls != 0 {
		t.Fatal("peer managed credentials")
	}
	if result := r.run(t, AdminSender, req); result.MCP == nil || result.MCP.ToolsCount != 3 || calls != 1 {
		t.Fatal("owner operation failed")
	}
	r.node.Deps.MCP = func(context.Context, api.MCPDefinition, api.MCPMachineRequest) (*api.MCPMachineResult, error) {
		return nil, errors.New("private-access")
	}
	if result := r.run(t, AdminSender, req); !result.Denied || strings.Contains(result.Error, "private-access") {
		t.Fatal("operation error leaked")
	}
}

// Signing in or out changes credentials shared on the computer: only for
// the owner it accepted. Testing and status are reads.
func TestMCPSignInNeedsTheAcceptedOwner(t *testing.T) {
	r := newRig(t)
	calls := 0
	r.node.Deps.MCP = func(_ context.Context, d api.MCPDefinition, in api.MCPMachineRequest) (*api.MCPMachineResult, error) {
		calls++
		return &api.MCPMachineResult{Name: d.Name, Status: "ok"}, nil
	}
	d := api.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}
	op := func(action string) api.SpawnRequest {
		return api.SpawnRequest{CLI: api.MCPCLI, MCPDefinition: &d, MCP: &api.MCPMachineRequest{Name: d.Name, Action: action}}
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return errors.New("not the accepted owner") }
	for _, action := range []string{"login", "complete", "logout"} {
		if res := r.run(t, AdminSender, op(action)); !res.Denied || calls != 0 {
			t.Fatalf("%s for an owner the computer did not accept: %+v", action, res)
		}
	}
	if res := r.run(t, AdminSender, op("status")); res.MCP == nil || calls != 1 {
		t.Fatalf("status: %+v", res)
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return nil }
	if res := r.run(t, AdminSender, op("logout")); res.MCP == nil || calls != 2 {
		t.Fatalf("accepted owner: %+v", res)
	}
}
