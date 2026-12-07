package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/config"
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
	writeTranscriptLine(t, dir, id, mod, `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"myco join"}}]}}`)
}

func writeTranscriptLine(t *testing.T, dir, id string, mod time.Time, line string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

const (
	sessA = "11111111-2222-4333-8444-555555555555"
	sessB = "66666666-2222-4333-8444-555555555555"
	sessC = "77777777-2222-4333-8444-555555555555"
)

// claudeRig is a home folder with a project (and a subfolder) and a Claude
// config folder outside it.
func claudeRig(t *testing.T) (env func(string) string, home, proj, sub, cfg string) {
	t.Helper()
	home = realPath(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	proj = filepath.Join(home, "my.proj")
	sub = filepath.Join(proj, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg = t.TempDir()
	return mapEnv(map[string]string{"CLAUDE_CONFIG_DIR": cfg}), home, proj, sub, cfg
}

func projectDir(cfg, folder string) string {
	return filepath.Join(cfg, "projects", claudeProjectChars.ReplaceAllString(folder, "-"))
}

func TestRecentClaudeSession(t *testing.T) {
	env, _, proj, sub, cfg := claudeRig(t)
	now := time.Now()
	dir := projectDir(cfg, proj)
	writeTranscript(t, dir, sessB, now.Add(-10*time.Minute))
	if id, ok := recentClaudeSession(env, sub, now); ok {
		t.Fatalf("a transcript idle for 10 minutes is not this session: %s", id)
	}
	writeTranscript(t, dir, sessA, now.Add(-time.Second))
	if err := os.WriteFile(filepath.Join(dir, "notes.jsonl"), []byte("myco\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// From a subfolder: the session started in its parent.
	if id, ok := recentClaudeSession(env, sub, now); !ok || id != sessA {
		t.Fatalf("got %q %v, want %s", id, ok, sessA)
	}
	if id, ok := recentClaudeSession(env, proj, now); !ok || id != sessA {
		t.Fatalf("got %q %v, want %s", id, ok, sessA)
	}
}

func TestRecentClaudeSessionAmbiguous(t *testing.T) {
	env, _, proj, sub, cfg := claudeRig(t)
	now := time.Now()
	writeTranscript(t, projectDir(cfg, proj), sessA, now.Add(-200*time.Millisecond))
	// A copy of this session (or a second terminal) at work in the same
	// folder writes its own transcript, newer still: nothing can be told.
	writeTranscript(t, projectDir(cfg, proj), sessB, now.Add(-100*time.Millisecond))
	if id, ok := recentClaudeSession(env, proj, now); ok {
		t.Fatalf("two live sessions in one folder: guessed %s", id)
	}
	// Also when the other one is in the subfolder this command runs in.
	if err := os.Remove(filepath.Join(projectDir(cfg, proj), sessB+".jsonl")); err != nil {
		t.Fatal(err)
	}
	writeTranscript(t, projectDir(cfg, sub), sessC, now)
	if id, ok := recentClaudeSession(env, sub, now); ok {
		t.Fatalf("live sessions in a folder and its parent: guessed %s", id)
	}
}

func TestRecentClaudeSessionLimits(t *testing.T) {
	env, home, proj, sub, cfg := claudeRig(t)
	now := time.Now()
	// A session in the home folder is not one of its project's.
	writeTranscript(t, projectDir(cfg, home), sessB, now)
	if id, ok := recentClaudeSession(env, sub, now); ok {
		t.Fatalf("walked up to the home folder: %s", id)
	}
	if id, ok := recentClaudeSession(env, home, now); !ok || id != sessB {
		t.Fatalf("run in the home folder itself: %q %v", id, ok)
	}
	if err := os.Remove(filepath.Join(projectDir(cfg, home), sessB+".jsonl")); err != nil {
		t.Fatal(err)
	}
	// A file dated in the future says nothing about now.
	writeTranscript(t, projectDir(cfg, proj), sessA, now.Add(time.Hour))
	if id, ok := recentClaudeSession(env, proj, now); ok {
		t.Fatalf("future transcript: %s", id)
	}
	// A recent transcript that never mentions myco did not run this command.
	writeTranscriptLine(t, projectDir(cfg, proj), sessA, now, `{"type":"user","message":"hello"}`)
	if id, ok := recentClaudeSession(env, proj, now); ok {
		t.Fatalf("transcript without myco: %s", id)
	}
}

func TestRecentClaudeSessionResolvedPathFirst(t *testing.T) {
	env, home, proj, _, cfg := claudeRig(t)
	link := filepath.Join(home, "link")
	if err := os.Symlink(proj, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	now := time.Now()
	// Claude Code names the folder by its resolved path.
	writeTranscript(t, projectDir(cfg, proj), sessA, now)
	if id, ok := recentClaudeSession(env, link, now); !ok || id != sessA {
		t.Fatalf("via a symlink: %q %v", id, ok)
	}
}

func TestJoinGuessNeverPicksIdentity(t *testing.T) {
	env, _, proj, _, cfg := claudeRig(t)
	t.Chdir(proj)
	wd, _ := os.Getwd()
	writeTranscript(t, projectDir(cfg, wd), sessA, time.Now())
	get := mapEnv(map[string]string{"CLAUDECODE": "1", "CLAUDE_CONFIG_DIR": cfg})
	if b := detectJoinBinding(get); b.Harness != "claude" || b.SessionID != sessA {
		t.Fatalf("older Claude Code (CLAUDECODE=1, no session id): %+v", b)
	}
	// Other commands choose their identity from detectBinding: no guess.
	if b := detectBinding(get); b.SessionID != "" {
		t.Fatalf("identity from a transcript guess: %+v", b)
	}
	// Outside Claude Code the transcripts are not looked at.
	if b := detectJoinBinding(env); b.SessionID != "" {
		t.Fatalf("outside Claude Code: %+v", b)
	}
}

func TestPickSessionProfileHonoursOtherAgent(t *testing.T) {
	def := filepath.Join(t.TempDir(), "config.yaml")
	for _, name := range []string{"mine", "other"} {
		sid := "s-" + name
		if err := config.Save(config.ProfilePath(def, name), &config.Config{Hub: "http://hub.test", Agent: name, Token: "fixture-" + name, SessionID: sid}); err != nil {
			t.Fatal(err)
		}
	}
	if p, _, _ := pickSessionProfile(mapEnv(nil), def, "s-mine"); filepath.Base(p) != "mine.yaml" {
		t.Fatalf("own session: %s", p)
	}
	if p, _, byEnv := pickSessionProfile(mapEnv(map[string]string{"MYCO_AGENT": "mine"}), def, "s-mine"); filepath.Base(p) != "mine.yaml" || !byEnv {
		t.Fatalf("MYCO_AGENT names the session's own: %s", p)
	}
	// MYCO_AGENT names an agent of another session: nothing is picked here,
	// so the command acts as that agent (or says there is none).
	if p, all, _ := pickSessionProfile(mapEnv(map[string]string{"MYCO_AGENT": "other"}), def, "s-mine"); p != "" || all != nil {
		t.Fatalf("MYCO_AGENT ignored: %s", p)
	}
}

func TestJoinWithBothSessionIDsAsksWhich(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := &harnessT{t, map[string]string{"MYCO_HUB": "http://127.0.0.1:1", "MYCO_ENROLL_TOKEN": "fixture-enroll",
		"MYCO_CONFIG": filepath.Join(home, "agent.yaml"), "CLAUDE_CODE_SESSION_ID": "c1", "CODEX_THREAD_ID": "t1"}}
	code, _, stderr := h.run("join", "--dry-run")
	if code != ExitUsage || !strings.Contains(stderr, "--harness claude or --harness codex") {
		t.Fatalf("both ids: exit %d %s", code, stderr)
	}
}
