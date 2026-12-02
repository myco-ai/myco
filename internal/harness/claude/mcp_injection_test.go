package claude

import (
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnifiedMCPClaudeOverlayLifecycleAndRedaction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake CLI")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	argsPath := filepath.Join(dir, "args")
	copyPath := filepath.Join(dir, "overlay")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE_ARGS"
last=''
for arg do
 if [ "$last" = '--mcp-config' ]; then cp "$arg" "$CAPTURE_OVERLAY"; fi
 last="$arg"
done
cat >/dev/null
printf '%s\n' '{"type":"result","result":"private-access","session_id":"s1"}'
`
	if e := os.WriteFile(bin, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	// This EOF-based fixture exercises the preserved one-shot path.
	h, e := New(harness.Options{Args: []string{"--input-format", "text"}, Binary: bin})
	if e != nil {
		t.Fatal(e)
	}
	servers := []mcp.Server{{Definition: domain.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth"}, Headers: map[string]string{"Authorization": "Bearer private-access"}}}
	for _, access := range []harness.Access{harness.AccessWorkspace, harness.AccessReadonly} {
		var events []harness.Event
		result, e := h.Run(context.Background(), harness.Request{Prompt: "hello", Workdir: dir, Access: access, MCP: servers, Env: []string{"CAPTURE_ARGS=" + argsPath, "CAPTURE_OVERLAY=" + copyPath}, OnEvent: func(ev harness.Event) { events = append(events, ev) }})
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := os.ReadFile(argsPath)
		args := strings.Split(strings.TrimSpace(string(raw)), "\n")
		var overlay string
		for i, a := range args {
			if a == "--mcp-config" {
				overlay = args[i+1]
			}
		}
		if overlay == "" || strings.Contains(string(raw), "private-access") || strings.Contains(string(raw), "--strict-mcp-config") {
			t.Fatal("unsafe overlay arguments")
		}
		if _, e = os.Stat(overlay); !os.IsNotExist(e) {
			t.Fatal("overlay survived turn")
		}
		raw, _ = os.ReadFile(copyPath)
		if !strings.Contains(string(raw), `"Authorization":"Bearer private-access"`) {
			t.Fatal("private file did not contain header")
		}
		if strings.Contains(string(raw), "refresh_token") {
			t.Fatal("refresh token injected")
		}
		if strings.Contains(strings.Join(args, "\n"), "mcp__tracker") != (access != harness.AccessReadonly) {
			t.Fatal("wrong MCP allow rule")
		}
		raw, _ = json.Marshal(events)
		if result.Output != "[redacted]" || strings.Contains(string(raw), "private-access") {
			t.Fatal("result/event leaked credential")
		}
	}
}
