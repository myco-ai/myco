package cli

import (
	"database/sql"
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionImportListDryRunAndJoin(t *testing.T) {
	oldEnv := environ
	environ = func() []string { return nil }
	t.Cleanup(func() { environ = oldEnv })
	home, cwd := t.TempDir(), t.TempDir()
	testutil.SetHome(t, home)
	path := filepath.Join(home, ".t3", "userdata", "state.sqlite")
	os.MkdirAll(filepath.Dir(path), 0700)
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE projection_projects(project_id TEXT,workspace_root TEXT);CREATE TABLE projection_threads(thread_id TEXT,project_id TEXT,title TEXT,worktree_path TEXT,updated_at TEXT,deleted_at TEXT);CREATE TABLE provider_session_runtime(thread_id TEXT,provider_name TEXT,resume_cursor_json TEXT,runtime_payload_json TEXT,last_seen_at TEXT);INSERT INTO projection_projects VALUES('p',?);INSERT INTO projection_threads VALUES('t','p','Fix dashboard',NULL,'2026-11-01T00:00:00Z',NULL);INSERT INTO provider_session_runtime VALUES('t','codex','{"threadId":"native-id"}','{}','2026-11-01T00:00:00Z');`, cwd)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	transcript := filepath.Join(home, ".codex", "sessions", "2026", "11", "01", "rollout-native-id.jsonl")
	os.MkdirAll(filepath.Dir(transcript), 0700)
	b, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": "native-id", "cwd": cwd}})
	os.WriteFile(transcript, append(b, '\n'), 0600)
	configPath := filepath.Join(home, ".myco", "config.yaml")
	h := &harnessT{t, map[string]string{"HOME": home, "MYCO_CONFIG": configPath, "CODEX_HOME": filepath.Join(home, ".codex")}}
	code, out, errb := h.run("session", "import", "--from", "t3code", "--list")
	if code != 0 || !strings.Contains(out, "state.sqlite:t:native-id") || strings.Contains(out, "unsupported") {
		t.Fatalf("list %d %s %s", code, out, errb)
	}
	code, out, errb = h.run("session", "import", "--from", "t3code", "--ids", "state.sqlite:t:native-id", "--fork", "--dry-run")
	if code != ExitDryRun || !strings.Contains(out, `"fork": true`) {
		t.Fatalf("dry run %d %s %s", code, out, errb)
	}
	if _, e = os.Stat(configPath); !os.IsNotExist(e) {
		t.Fatal("dry-run wrote profile")
	}
	code, _, errb = h.run("session", "import", "--from", "t3code", "--ids", "stale", "--dry-run")
	if code != ExitNotFound || !strings.Contains(errb, `"retryable":false`) {
		t.Fatalf("stale %d %s", code, errb)
	}
	code, _, errb = h.run("session", "import", "--from", "orca", "--list")
	if code != ExitUsage || !strings.Contains(errb, "unsupported_source") {
		t.Fatalf("orca %d %s", code, errb)
	}
	// A real Hub enrollment through the existing join path. Forking is deferred
	// to the first task; import does not start a CLI or modify the transcript.
	hub := newHub(t)
	admin := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(t.TempDir(), "admin.yaml")}}
	code, out, errb = admin.run("enrollment", "create", "--name-prefix", "test-", "--max-uses", "4")
	if code != 0 {
		t.Fatalf("enrollment %d %s", code, errb)
	}
	var en struct{ Token string }
	if e = json.Unmarshal([]byte(out), &en); e != nil || en.Token == "" {
		t.Fatalf("enrollment output %s", out)
	}
	if e = config.SaveMachine(configPath, &config.Machine{MachineHub: config.MachineHub{Hub: hub, EnrollToken: en.Token, NamePrefix: "test-", Machine: "test"}}); e != nil {
		t.Fatal(e)
	}
	code, out, errb = h.run("session", "import", "--from", "t3code", "--ids", "state.sqlite:t:native-id", "--fork")
	if code != 0 {
		t.Fatalf("import %d %s %s", code, out, errb)
	}
	var result struct{ Results []struct{ Agent string } }
	json.Unmarshal([]byte(out), &result)
	if len(result.Results) != 1 {
		t.Fatal(out)
	}
	code, out, errb = admin.run("agent", "get", "--name", result.Results[0].Agent)
	if code != 0 {
		t.Fatalf("agent %d %s", code, errb)
	}
	var agent api.Agent
	json.Unmarshal([]byte(out), &agent)
	if agent.Binding.Workdir != cwd || !strings.HasPrefix(agent.Binding.SessionID, "fork:native-id:") || agent.DisplayName != "Fix dashboard" {
		t.Fatalf("wrong imported binding: %+v", agent)
	}
	after, _ := os.ReadFile(transcript)
	if string(after) != string(append(b, '\n')) {
		t.Fatal("original transcript modified")
	}
}
