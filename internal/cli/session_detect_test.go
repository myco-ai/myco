package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mapEnv(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDetectBindingCodexThread(t *testing.T) {
	b := detectBinding(mapEnv(map[string]string{"CODEX_THREAD_ID": "019a0000-aaaa-7bbb-8ccc-000000000001"}))
	if b.Harness != "codex" || b.SessionID != "019a0000-aaaa-7bbb-8ccc-000000000001" || b.Environment == "" {
		t.Fatalf("codex: %+v", b)
	}
	// Claude Code's own id wins: it is set only by the session running us.
	b = detectBinding(mapEnv(map[string]string{"CODEX_THREAD_ID": "x", "CLAUDE_CODE_SESSION_ID": "c1"}))
	if b.Harness != "claude" || b.SessionID != "c1" {
		t.Fatalf("claude over codex: %+v", b)
	}
}

func writeTranscript(t *testing.T, dir, id string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestRecentClaudeSession(t *testing.T) {
	cfg := t.TempDir()
	proj := filepath.Join(t.TempDir(), "my.proj")
	sub := filepath.Join(proj, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	key := claudeProjectChars.ReplaceAllString(realPath(proj), "-")
	dir := filepath.Join(cfg, "projects", key)
	const live, old, older = "11111111-2222-4333-8444-555555555555", "66666666-2222-4333-8444-555555555555", "77777777-2222-4333-8444-555555555555"
	writeTranscript(t, dir, old, now.Add(-10*time.Minute))
	env := mapEnv(map[string]string{"CLAUDE_CONFIG_DIR": cfg})

	if id, ok := recentClaudeSession(env, sub, now); ok {
		t.Fatalf("a transcript idle for 10 minutes is not this session: %s", id)
	}
	writeTranscript(t, dir, older, now.Add(-time.Minute))
	writeTranscript(t, dir, live, now.Add(-time.Second))
	if err := os.WriteFile(filepath.Join(dir, "notes.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// From a subfolder: the session started in its parent.
	if id, ok := recentClaudeSession(env, sub, now); !ok || id != live {
		t.Fatalf("got %q %v, want %s", id, ok, live)
	}
	if id, ok := recentClaudeSession(env, proj, now); !ok || id != live {
		t.Fatalf("got %q %v, want %s", id, ok, live)
	}
}

func TestDetectBindingClaudeWithoutSessionID(t *testing.T) {
	cfg := t.TempDir()
	proj := t.TempDir()
	t.Chdir(proj)
	wd, _ := os.Getwd()
	const id = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	writeTranscript(t, filepath.Join(cfg, "projects", claudeProjectChars.ReplaceAllString(wd, "-")), id, time.Now())

	b := detectBinding(mapEnv(map[string]string{"CLAUDECODE": "1", "CLAUDE_CONFIG_DIR": cfg}))
	if b.Harness != "claude" || b.SessionID != id {
		t.Fatalf("older Claude Code (CLAUDECODE=1, no session id): %+v", b)
	}
	// Outside Claude Code the transcripts are not looked at.
	if b = detectBinding(mapEnv(map[string]string{"CLAUDE_CONFIG_DIR": cfg})); b.SessionID != "" {
		t.Fatalf("outside Claude Code: %+v", b)
	}
}
