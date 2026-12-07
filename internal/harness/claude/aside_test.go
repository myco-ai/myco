package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
	config := filepath.Join(dir, "config")
	work := filepath.Join(dir, "project")
	_ = os.MkdirAll(config, 0700)
	_ = os.MkdirAll(work, 0700)
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	t.Setenv("TEST_ASIDE_LOG", log)
	script := `#!/bin/sh
if [ "$1" = --version ];then echo "2.1.314 (Claude Code)";exit;fi
if [ "$1" = --help ];then printf 'help\n' >> "$TEST_ASIDE_LOG.help"; echo '--restricted --safe-mode --no-session-persistence --fork-session --strict-mcp-config --permission-prompts --setting-sources';exit;fi
printf '%s\n' "$@" > "$TEST_ASIDE_LOG"
previous=
for arg in "$@";do if [ "$previous" = --settings ];then cp "$arg" "$TEST_ASIDE_LOG.settings";fi;previous="$arg";done
[ -z "$MYCO_TOKEN" ] || exit 7
[ -z "$CLAUDE_CODE_REMOTE_SESSION_ID" ] || exit 8
cat >/dev/null
printf '%s\n' '{"type":"result","subtype":"success","session_id":"aside-copy","result":"private answer","usage":{"input_tokens":10,"output_tokens":2}}'
`
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	script = strings.ReplaceAll(script, `"$TEST_ASIDE_LOG.help"`, quote(log+".help"))
	script = strings.ReplaceAll(script, `"$TEST_ASIDE_LOG.settings"`, quote(log+".settings"))
	script = strings.ReplaceAll(script, `"$TEST_ASIDE_LOG"`, quote(log))
	if e := os.WriteFile(binary, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	h, _ := New(harness.Options{Binary: binary})
	c := h.(*claude)
	c.asideGuard = func(context.Context, string, []string) ([]string, error) { return nil, nil }
	_ = os.MkdirAll(filepath.Join(config, "projects", "fixture"), 0700)
	_ = os.WriteFile(filepath.Join(config, "projects", "fixture", "source.jsonl"), []byte("{}\n"), 0600)
	t.Cleanup(c.Close)
	if e := c.CheckAside(context.Background(), harness.Request{}); e != nil {
		t.Fatal(e)
	}
	res, e := c.RunAside(context.Background(), harness.Request{SessionID: "source", Fork: true, Workdir: work, Prompt: "private question"})
	if e != nil || res.Output != "private answer" || res.SessionID == "source" {
		t.Fatalf("%+v %v", res, e)
	}
	raw, _ := os.ReadFile(log)
	args := string(raw)
	for _, flag := range []string{"--safe-mode", "--restricted", "--no-session-persistence", "--fork-session", "--strict-mcp-config", "--tools\n\n", "--permission-mode\nplan"} {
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
	helps, _ := os.ReadFile(log + ".help")
	if strings.Count(string(helps), "help") != 1 {
		t.Fatal("capability probe was not cached")
	}
	settings, _ := os.ReadFile(log + ".settings")
	if strings.Contains(string(settings), "Read(") || strings.Contains(string(settings), "Glob(") || !strings.Contains(string(settings), `"blockReadsOutsideWorkingDirectories":true`) {
		t.Fatal("credential path restrictions missing")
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

func TestAsideRequiresEnforcedWorkingDirectoryReads(t *testing.T) {
	for _, v := range []string{"2.1.256 (Claude Code)", "2.0.99", "unknown", "2.1.257-beta"} {
		if asidePathPolicySupported(v) {
			t.Fatalf("unqualified CLI %s", v)
		}
	}
	for _, v := range []string{"2.1.257 (Claude Code)", "2.1.314 (Claude Code)", "2.2.0", "3.0.0"} {
		if !asidePathPolicySupported(v) {
			t.Fatalf("supported CLI %s", v)
		}
	}
}

func TestAsideOAuthCopyContainsOnlyUnexpiredAccess(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".credentials.json")
	write := func(expires int64) {
		raw, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{"accessToken": "synthetic-access", "refreshToken": "must-not-copy", "expiresAt": expires}})
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(time.Now().Add(time.Hour).UnixMilli())
	if got := asideOAuthToken(context.Background(), home); got != "synthetic-access" {
		t.Fatal("access token not isolated")
	}
	write(time.Now().Add(-time.Hour).UnixMilli())
	if got := asideOAuthToken(context.Background(), home); got != "" {
		t.Fatal("expired token admitted")
	}
}
