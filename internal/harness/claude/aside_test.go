package claude

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

func TestAsideRestrictedForkDoesNotTraceOrPersist(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "claude")
	log := filepath.Join(dir, "args")
	trace := filepath.Join(dir, "trace")
	t.Setenv("MYCO_TRACE_DIR", trace)
	t.Setenv("MYCO_TOKEN", "secret")
	t.Setenv("CLAUDE_CODE_REMOTE_SESSION_ID", "parent")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("TEST_ASIDE_LOG", log)
	script := `#!/bin/sh
if [ "$1" = --help ];then echo '--restricted --safe-mode --no-session-persistence --fork-session --strict-mcp-config --permission-prompts --setting-sources';exit;fi
printf '%s\n' "$@" > "$TEST_ASIDE_LOG"
[ -z "$MYCO_TOKEN" ] || exit 7
[ -z "$CLAUDE_CODE_REMOTE_SESSION_ID" ] || exit 8
cat >/dev/null
printf '%s\n' '{"type":"result","subtype":"success","session_id":"aside-copy","result":"private answer","usage":{"input_tokens":10,"output_tokens":2}}'
`
	if e := os.WriteFile(binary, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	h, _ := New(harness.Options{Binary: binary})
	c := h.(*claude)
	t.Cleanup(c.Close)
	res, e := c.RunAside(context.Background(), harness.Request{SessionID: "source", Fork: true, Workdir: dir, Prompt: "private question"})
	if e != nil || res.Output != "private answer" || res.SessionID == "source" {
		t.Fatalf("%+v %v", res, e)
	}
	raw, _ := os.ReadFile(log)
	args := string(raw)
	for _, flag := range []string{"--safe-mode", "--restricted", "--no-session-persistence", "--fork-session", "--strict-mcp-config", "--tools\nRead,Glob,Grep", "--permission-mode\nplan"} {
		if !strings.Contains(args, flag) {
			t.Fatalf("missing %s", flag)
		}
	}
	lines := strings.Split(strings.TrimSpace(args), "\n")
	for i, v := range lines {
		if v == "--settings" && i+1 < len(lines) {
			if _, e := os.Stat(lines[i+1]); !os.IsNotExist(e) {
				t.Fatal("private settings retained")
			}
		}
	}
	if strings.Contains(args, "Bash(myco") {
		t.Fatal("messaging allowed")
	}
	if _, e = os.Stat(trace); !os.IsNotExist(e) {
		t.Fatal("aside traced")
	}
}

func TestAsideDefaultProviderKeepsAuthentication(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "inherited")
	t.Setenv("MYCO_TOKEN", "hub-credential")
	if e := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"configured","ANTHROPIC_BASE_URL":"https://provider.example","MYCO_TOKEN":"never","UNRELATED":"ignored"},"hooks":{"Stop":[]}}`), 0600); e != nil {
		t.Fatal(e)
	}
	env := asideProviderEnvironment(harness.Request{})
	if env["ANTHROPIC_AUTH_TOKEN"] != "configured" || env["ANTHROPIC_BASE_URL"] != "https://provider.example" || env["MYCO_TOKEN"] != "" || env["UNRELATED"] != "" {
		t.Fatal("provider isolation failed")
	}
	env = asideProviderEnvironment(harness.Request{Provider: &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "pinned"}}})
	if env["ANTHROPIC_AUTH_TOKEN"] != "pinned" || env["ANTHROPIC_BASE_URL"] != "" {
		t.Fatal("pinned provider not authoritative")
	}
}
