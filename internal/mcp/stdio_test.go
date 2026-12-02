package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/domain"
	"os"
	"testing"
)

func TestMCPStdioHelper(t *testing.T) {
	if os.Getenv("MYCO_MCP_STDIO_FIXTURE") != "1" {
		return
	}
	if os.Getenv("DEMO_KEY") != "private-env" {
		os.Exit(4)
	}
	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var in struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &in) != nil {
			os.Exit(5)
		}
		if in.ID == 0 {
			continue
		}
		var result any
		switch in.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]string{"name": "read"}}}
		default:
			os.Exit(6)
		}
		enc.Encode(map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": result})
	}
	os.Exit(0)
}
func TestMCPStdioConnectionListsWithoutInvoking(t *testing.T) {
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	manager := NewManager(&memoryStore{})
	s := Server{Definition: domain.MCPDefinition{Name: "local", Transport: "stdio", Command: binary, Args: []string{"-test.run=^TestMCPStdioHelper$"}, Auth: "env", Env: []string{"MYCO_MCP_STDIO_FIXTURE", "DEMO_KEY"}}, Env: map[string]string{"MYCO_MCP_STDIO_FIXTURE": "1", "DEMO_KEY": "private-env"}}
	count, e := manager.Test(context.Background(), s)
	if e != nil || count != 1 {
		t.Fatal("stdio MCP test failed", e)
	}
}
