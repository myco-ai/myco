package agenttools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedMCPACPOwnConfigurationInventory(t *testing.T) {
	for cli, rel := range map[string]string{"gemini": ".gemini/settings.json", "qwen": ".qwen/settings.json", "cursor": ".cursor/mcp.json", "kiro": ".kiro/settings/mcp.json", "antigravity": ".gemini/antigravity-cli/settings.json"} {
		t.Run(cli, func(t *testing.T) {
			home := t.TempDir()
			project := t.TempDir()
			path := filepath.Join(home, filepath.FromSlash(rel))
			os.MkdirAll(filepath.Dir(path), 0700)
			os.WriteFile(path, []byte(`{"mcpServers":{"tracker":{"url":"https://example.com/mcp?token=private-value","headers":{"Authorization":"private-value"}}}}`), 0600)
			inv := Scan(cli, Options{Home: home, Project: project})
			raw, _ := json.Marshal(inv)
			if len(inv.MCP) != 1 || inv.MCP[0].Name != "tracker" || strings.Contains(string(raw), "private-value") {
				t.Fatal("unsafe/missing ACP inventory")
			}
		})
	}
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	path := filepath.Join(home, "config", "opencode", "opencode.jsonc")
	os.MkdirAll(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte(`{/*comment*/"mcp":{"tracker":{"type":"remote","url":"https://example.com/mcp","headers":{"Authorization":"private-value"}},},}`), 0600)
	inv := Scan("opencode", Options{Home: home})
	raw, _ := json.Marshal(inv)
	if len(inv.MCP) != 1 || strings.Contains(string(raw), "private-value") {
		t.Fatal("JSONC collision inventory failed")
	}
}
