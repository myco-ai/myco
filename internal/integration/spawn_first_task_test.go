package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/testutil"
)

// A real Hub, machine runner, profile rescan, CLI adapter, and session binding.
// Fake CLIs emit the actual Claude/Codex wire formats without calling a model.
func TestSpawnFirstTaskCreatesSessionThenResumes(t *testing.T) {
	testutil.NeedsPOSIXShell(t)
	for _, name := range []string{"claude", "codex"} {
		t.Run(name, func(t *testing.T) {
			home := isolatedHome(t)
			bin := t.TempDir()
			// Discover only the fake model CLI. Probing locally installed CLIs
			// can launch package installers that outlive the runner and write
			// into this test's HOME while TempDir is being removed.
			for _, tool := range []string{"cat", "basename"} {
				path, err := exec.LookPath(tool)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
					t.Fatal(err)
				}
			}
			logfile := filepath.Join(home, "invocations")
			t.Setenv("SPAWN_TEST_LOG", logfile)
			if err := os.WriteFile(filepath.Join(bin, name), []byte(spawnSessionCLI), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			dir := filepath.Join(home, "project")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			c := ctx(t)
			h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
			link, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{Kind: "link", AllowFrom: []string{"lead"}, MaxUses: 1, TTLSeconds: 3600}, false)
			if err != nil {
				t.Fatal(err)
			}
			lead := newCLI(t, h, filepath.Join(home, "lead.yaml"))
			lead.must(c, "agent", "register", "--name", "lead")
			box := newCLI(t, h, filepath.Join(home, ".myco", "config.yaml"))
			delete(box.env, "MYCO_HUB")
			delete(box.env, "MYCO_ADMIN_TOKEN")
			box.env["PATH"] = os.Getenv("PATH")
			box.must(c, "machine", "join", "--link", link.JoinURL, "--machine", "demo", "--no-service")
			box.must(c, "runner", "env", "capture", "--agent", "demo-machine", "--var", "SPAWN_TEST_LOG")
			runnerLog := filepath.Join(home, "runner.log")
			rctx, stop := context.WithCancel(c)
			done := make(chan struct{})
			go func() {
				defer close(done)
				box.run(rctx, "runner", "start", "--all", "--log-level", "info", "--log-file", runnerLog)
			}()
			t.Cleanup(func() { stop(); <-done })
			start := time.Now()
			out := lead.must(c, "agent", "spawn", "--on", "demo", "--dir", dir, "--cli", name, "--name", "worker", "--description", "reviews the project", "--timeout", "20s")
			var result struct{ Result api.SpawnResult }
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			if !harness.IsNewSession(result.Result.SessionID) || result.Result.Reply != "" {
				t.Fatalf("not a pending new session: %+v", result.Result)
			}
			if b, _ := os.ReadFile(logfile); len(b) != 0 {
				t.Fatalf("spawn invoked CLI before a task: %s", b)
			}
			out = lead.must(c, "message", "send", "--to", "demo-worker", "--body", "first real task", "--wait", "20s")
			if !strings.Contains(out, "fresh") {
				t.Fatalf("first task resumed marker: %s", out)
			}
			elapsed := time.Since(start)
			if b, e := os.ReadFile(runnerLog); e == nil {
				for _, line := range strings.Split(string(b), "\n") {
					if strings.Contains(line, "agent=demo-worker ") && strings.Contains(line, "run latency") {
						t.Log(line)
					}
				}
			}
			a, err := h.admin().GetAgent(c, "demo-worker")
			if err != nil || a.Binding.SessionID != "created-session-demo-worker" {
				t.Fatalf("real session not saved: %+v %v", a, err)
			}
			local, err := config.Load(config.ProfilePath(filepath.Join(home, ".myco", "config.yaml"), "demo-worker"))
			if err != nil || local.SessionID != a.Binding.SessionID || local.Runner.InitialContext != "" {
				t.Fatalf("local/native binding not persisted after first task: %v", err)
			}
			out = lead.must(c, "message", "send", "--to", "demo-worker", "--body", "second real task", "--wait", "20s")
			if !strings.Contains(out, "resumed") {
				t.Fatalf("second task did not resume: %s", out)
			}
			b, _ := os.ReadFile(logfile)
			if string(b) != "fresh\nresumed\n" {
				t.Fatalf("unexpected CLI turns: %s", b)
			}
			prompt, _ := os.ReadFile(logfile + ".prompts")
			for _, want := range []string{"reviews the project", "This session was started by agent", "first real task"} {
				if !strings.Contains(string(prompt), want) {
					t.Fatalf("initial context missing %q", want)
				}
			}
			lead.must(c, "agent", "spawn", "--on", "demo", "--dir", dir, "--cli", name, "--name", "prompt-worker", "--prompt", "perform initial instructions", "--timeout", "20s")
			out = lead.must(c, "message", "send", "--to", "demo-prompt-worker", "--body", "after initial instructions", "--wait", "20s")
			if !strings.Contains(out, "resumed") {
				t.Fatalf("--prompt was not the first real task: %s", out)
			}
			b, _ = os.ReadFile(logfile)
			if string(b) != "fresh\nresumed\nfresh\nresumed\n" {
				t.Fatalf("unexpected turns after --prompt: %s", b)
			}
			t.Logf("spawn through first real reply: %dms (local real Hub, no model)", elapsed.Milliseconds())
		})
	}
}

const spawnSessionCLI = `#!/bin/sh
case " $* " in *" --version "*) echo 'test-cli 1.0'; exit 0;; esac
# Ignore capability/login discovery: only exec/-p requests are model turns.
case "$0" in
 *codex) case " $* " in *" exec "*) ;; *) echo '{}'; exit 0;; esac;;
 *claude) case " $* " in *" --output-format stream-json "*) ;; *) echo '{}'; exit 0;; esac;;
esac
session="created-session-$(basename "$MYCO_CONFIG" .yaml)"
kind=fresh
case " $* " in *" --resume "*|*" resume "*) kind=resumed;; esac
respond() {
printf '%s\n' "$kind" >> "$SPAWN_TEST_LOG"
case "$0" in
 *claude) printf '{"type":"system","subtype":"init","session_id":"%s"}\n' "$session"; printf '{"type":"result","subtype":"success","is_error":false,"result":"%s","session_id":"%s"}\n' "$kind" "$session";;
 *) printf '{"type":"thread.started","thread_id":"%s"}\n' "$session";printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$kind";printf '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}\n';;
esac
}
case " $* " in *" --input-format stream-json "*) stream=1;; *) stream=0;; esac
if [ "$stream" = 0 ]; then cat >> "$SPAWN_TEST_LOG.prompts"; respond; exit; fi
while IFS= read -r line; do
 case "$line" in
 *'"subtype":"initialize"'*) printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"myco-init","response":{}}}';;
 *'"type":"user"'*) printf '%s\n' "$line" >> "$SPAWN_TEST_LOG.prompts"; respond; kind=resumed;;
 *'"subtype":"interrupt"'*) exit;;
 esac
done
`
