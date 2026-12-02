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
