package codex

import (
	"context"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnifiedMCPCodexEnvironmentAndRedaction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake CLI")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	capture := filepath.Join(dir, "args")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE_ARGS"
found=0
for arg do
 case "$arg" in mcp_servers.tracker.bearer_token_env_var=*) name="${arg#*=}"; name="${name#\"}"; name="${name%\"}"; value="$(printenv "$name")"; test "$value" = 'private-access' || exit 9; found=1;; esac
done
[ "$found" = 1 ] || exit 8
cat >/dev/null
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"private-access"}}'
`
	if e := os.WriteFile(bin, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	h, e := New(harness.Options{Binary: bin})
	if e != nil {
		t.Fatal(e)
	}
	servers := []mcp.Server{{Definition: domain.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth"}, Headers: map[string]string{"Authorization": "Bearer private-access"}}}
	result, e := h.Run(context.Background(), harness.Request{Prompt: "hello", Workdir: dir, MCP: servers, Env: []string{"CAPTURE_ARGS=" + capture}})
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(capture)
	if strings.Contains(string(raw), "private-access") || !strings.Contains(string(raw), "bearer_token_env_var=") || result.Output != "[redacted]" {
		t.Fatal("unsafe Codex injection")
	}
}
