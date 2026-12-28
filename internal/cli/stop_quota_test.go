package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/testutil"
)

// At the end of a turn, a claude.ai cloud session whose quota the hub has
// not had for half an hour is asked, once, to report it; never again for a
// while, never on the Stop that follows, and never when it is fresh.
func TestStopHookAsksCloudSessionForQuota(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	hub := newHub(t)
	dir := t.TempDir()
	env := map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(dir, "cloud.yaml"),
		"CLAUDE_CODE_REMOTE_SESSION_ID": "demo-session", "CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}
	cloud := &harnessT{t, env}
	if code, out, e := cloud.run("agent", "register", "--name", "cloud", "--harness", "claude-cloud", "--session-id", "demo-session"); code != 0 {
		t.Fatalf("register: %s %s", out, e)
	}
	stop := func(active bool) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "demo-session", "stop_hook_active": active})
		var out, errb bytes.Buffer
		if code := Run(context.Background(), []string{"agent", "runtime", "asking-hook"}, bytes.NewReader(b), &out, &errb, func(k string) string { return env[k] }, false); code != 0 {
			t.Fatalf("hook: %d %s", code, errb.String())
		}
		return out.String()
	}
	state := stopQuotaPath(filepath.Join(home, ".myco"), "demo-session")
	forget := func() { // as if the last check was long ago
		st := readStopQuotaState(state)
		st.CheckedAt = time.Now().Add(-time.Hour)
		writeStopQuotaState(state, st)
	}

	// Never reported: asked, with this identity's profile.
	out := stop(false)
	var decision struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(out), &decision); err != nil || decision.Decision != "block" ||
		!strings.Contains(decision.Reason, "myco agent runtime quota --file - --config '"+env["MYCO_CONFIG"]+"'") || !strings.Contains(decision.Reason, `kinds ["rate_limit_event"]`) {
		t.Fatalf("decision: %q %v", out, err)
	}
	// The Stop it caused, and turns soon after: nothing (no hub call either).
	forget()
	if out := stop(true); out != "" {
		t.Fatalf("asked again on its own stop: %q", out)
	}
	if out := stop(false); out != "" {
		t.Fatalf("asked again within minutes: %q", out)
	}
	// After stopQuotaAskEvery it asks again, while still stale.
	st := readStopQuotaState(state)
	st.CheckedAt, st.AskedAt = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	writeStopQuotaState(state, st)
	if out := stop(false); !strings.Contains(out, `"block"`) {
		t.Fatalf("not asked after a while: %q", out)
	}

	// Reported (as the session would): fresh, so no more asking.
	now := time.Now().UTC()
	event := strings.NewReplacer("2026-11-28T12:11:24.557854Z", now.Format(time.RFC3339Nano), "1795885200", itoa(now.Add(time.Hour).Unix()), "1796090400", itoa(now.Add(24*time.Hour).Unix())).Replace(warningRateLimitEvent)
	file := filepath.Join(dir, "events.json")
	if err := os.WriteFile(file, []byte(`{"ccr":{"data":[`+event+`]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, o, e := cloud.run("agent", "runtime", "quota", "--file", file); code != 0 {
		t.Fatalf("report: %s %s", o, e)
	}
	st = readStopQuotaState(state)
	st.CheckedAt, st.AskedAt = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	writeStopQuotaState(state, st)
	if out := stop(false); out != "" {
		t.Fatalf("asked with fresh quota: %q", out)
	}
	// Only numbers and times reached the hub.
	code, o, _ := cloud.run("agent", "get", "--format", "json")
	var a api.Agent
	if code != 0 || json.Unmarshal([]byte(o), &a) != nil || a.Runtime == nil || a.Runtime.Quota == nil || len(a.Runtime.Quota.Windows) == 0 {
		t.Fatalf("quota on the hub: %s", o)
	}
}

func TestStopHookLeavesRunnerTurnsAndOtherHarnessesAlone(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	hub := newHub(t)
	dir := t.TempDir()
	env := map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(dir, "local.yaml"),
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}
	local := &harnessT{t, env}
	if code, out, e := local.run("agent", "register", "--name", "local", "--harness", "claude", "--session-id", "local-session"); code != 0 {
		t.Fatalf("register: %s %s", out, e)
	}
	stop := func() string {
		b, _ := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "local-session"})
		var out, errb bytes.Buffer
		Run(context.Background(), []string{"agent", "runtime", "asking-hook"}, bytes.NewReader(b), &out, &errb, func(k string) string { return env[k] }, false)
		return out.String()
	}
	if out := stop(); out != "" {
		t.Fatalf("a local Claude Code session (its status line reports) was asked: %q", out)
	}
	env["MYCO_MESSAGE_ID"] = "msg_demo"
	if _, err := os.Stat(stopQuotaPath(filepath.Join(home, ".myco"), "local-session")); err != nil {
		t.Fatal("the check was not recorded")
	}
	os.Remove(stopQuotaPath(filepath.Join(home, ".myco"), "local-session"))
	if out := stop(); out != "" {
		t.Fatalf("a runner's turn was asked: %q", out)
	}
	if _, err := os.Stat(stopQuotaPath(filepath.Join(home, ".myco"), "local-session")); err == nil {
		t.Fatal("a runner's turn checked quota")
	}
}
