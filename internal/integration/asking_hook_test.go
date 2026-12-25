package integration_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
)

// Claude Code's hook tells the hub when a session stops on a question to
// its person in the session; ending the turn, or waiting on the inbox
// again, clears it. The hook speaks only for the session's own agent and
// never fails.
func TestAskingHookTellsTheHub(t *testing.T) {
	c := ctx(t)
	dir := isolatedHome(t)
	h := startHub(t, filepath.Join(dir, "hub.db"), app.DefaultMessagePolicy())
	e := newCLI(t, h, filepath.Join(dir, "agent.yaml"))
	e.env["HOME"] = dir
	claudeDir := filepath.Join(dir, "claude")
	e.env["CLAUDE_CONFIG_DIR"] = claudeDir
	e.must(c, "agent", "register", "--name", "cloud-worker", "--harness", "claude-cloud", "--session-id", "demo-session")
	e.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "demo-session"

	hook := func(env *cliEnv, payload string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := cli.Run(c, []string{"agent", "runtime", "asking-hook"}, strings.NewReader(payload), &out, &errb, func(k string) string { return env.env[k] }, false)
		if code != 0 || out.Len() != 0 {
			t.Fatalf("hook: exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
		}
	}
	asking := func() string {
		t.Helper()
		ov, err := h.admin().Overview(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range ov.Agents {
			if a.Agent.Name == "cloud-worker" {
				if a.SessionAsking != "" && a.SessionAskingAt == nil {
					t.Fatalf("asking without a time: %+v", a)
				}
				return a.SessionAsking
			}
		}
		t.Fatal("cloud-worker missing from the overview")
		return ""
	}

	hook(e, `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","session_id":"local-uuid"}`)
	if got := asking(); got != "AskUserQuestion" {
		t.Fatalf("after PreToolUse: %q", got)
	}
	hook(e, `{"hook_event_name":"PostToolUse","tool_name":"AskUserQuestion"}`)
	if got := asking(); got != "" {
		t.Fatalf("after PostToolUse: %q", got)
	}
	hook(e, `{"hook_event_name":"PreToolUse","tool_name":"ExitPlanMode"}`)
	hook(e, `{"hook_event_name":"PreToolUse","tool_name":"Bash"}`) // other tools change nothing
	if got := asking(); got != "ExitPlanMode" {
		t.Fatalf("plan approval: %q", got)
	}
	// (stop_hook_active: the Stop after one myco blocked to ask for this
	// session's quota, which says nothing; see TestStopHookAsksCloudSessionForQuota.)
	hook(e, `{"hook_event_name":"Stop","stop_hook_active":true}`)
	if got := asking(); got != "" {
		t.Fatalf("after Stop: %q", got)
	}

	// Another session on the same computer speaks for nobody; garbage on
	// stdin, or no hub at all, is no failure.
	other := &cliEnv{t: t, env: map[string]string{}}
	for k, v := range e.env {
		other.env[k] = v
	}
	other.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "another-session"
	hook(other, `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion"}`)
	if got := asking(); got != "" {
		t.Fatalf("another session's question was reported: %q", got)
	}
	hook(e, `not json`)
	gone := &cliEnv{t: t, env: map[string]string{}}
	for k, v := range e.env {
		gone.env[k] = v
	}
	gone.env["MYCO_HUB"] = "http://127.0.0.1:1"
	hook(gone, `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion"}`)

	// Waiting on the inbox clears a question, and puts the hooks in
	// Claude Code's settings (a fresh cloud container has lost them).
	hook(e, `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion"}`)
	if code, _, stderr := e.run(c, "inbox", "wait", "--timeout", "1ms"); code != 7 {
		t.Fatalf("wait: exit %d %s", code, stderr)
	}
	if got := asking(); got != "" {
		t.Fatalf("after inbox wait: %q", got)
	}
	settings, err := os.ReadFile(filepath.Join(claudeDir, "settings.json"))
	if err != nil || strings.Count(string(settings), "agent runtime asking-hook") != 4 {
		t.Fatalf("settings after inbox wait: %v\n%s", err, settings)
	}
	e.must(c, "agent", "runtime", "asking-hook", "--uninstall")
	if code, _, _ := e.run(c, "inbox", "wait", "--timeout", "1ms"); code != 7 {
		t.Fatal("wait")
	}
	if b, _ := os.ReadFile(filepath.Join(claudeDir, "settings.json")); strings.Contains(string(b), "asking-hook") {
		t.Fatalf("inbox wait put the hooks back after --uninstall:\n%s", b)
	}
}
