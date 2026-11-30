package console_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/myco-ai/myco/internal/console"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestImportListAndJoinRevalidateSource(t *testing.T) {
	r := newRig(t)
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	p := filepath.Join(home, ".t3", "userdata", "state.sqlite")
	os.MkdirAll(filepath.Dir(p), 0700)
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`CREATE TABLE projection_projects(project_id TEXT,workspace_root TEXT);CREATE TABLE projection_threads(thread_id TEXT,project_id TEXT,title TEXT,worktree_path TEXT,updated_at TEXT,deleted_at TEXT);CREATE TABLE provider_session_runtime(thread_id TEXT,provider_name TEXT,resume_cursor_json TEXT,runtime_payload_json TEXT,last_seen_at TEXT);INSERT INTO projection_projects VALUES('p',?);INSERT INTO projection_threads VALUES('t','p','Trusted title',NULL,'2026-11-01T00:00:00Z',NULL);INSERT INTO provider_session_runtime VALUES('t','codex','{"threadId":"native-id"}','{}','2026-11-01T00:00:00Z');`, cwd)
	if e != nil {
		t.Fatal(e)
	}
	writeLines(t, filepath.Join(home, ".codex", "sessions", "2026", "11", "01", "rollout-native-id.jsonl"), map[string]any{"type": "session_meta", "payload": map[string]any{"id": "native-id", "cwd": cwd}})
	joins := 0
	l := &console.Local{Home: home, Device: "test", LookPath: func(string) (string, error) { return "/test/myco", nil }, ShellEnv: func() []string { return []string{"CODEX_HOME=" + filepath.Join(home, ".codex")} }}
	l.Run = func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
		if args[0] == "join" {
			joins++
			get := func(k string) string {
				if i := slices.Index(args, k); i >= 0 {
					return args[i+1]
				}
				return ""
			}
			if get("--harness") != "codex" || get("--session-id") != "native-id" || get("--display-name") != "Trusted title" || !slices.Contains(args, "--fork") {
				t.Errorf("untrusted request fields used: %v", args)
			}
			found := false
			for _, kv := range env {
				if kv == "MYCO_APP_WORKDIR="+cwd {
					found = true
				}
			}
			if !found {
				t.Error("source cwd not used")
			}
			return []byte(`{"agent":{"name":"imported"},"created":true}`), nil
		}
		if args[0] == "runner" {
			return []byte(`{"running":true}`), nil
		}
		return nil, fmt.Errorf("unexpected call %s", strings.Join(args, " "))
	}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: l}
	r.app.Config.Handler = b.Handler()
	code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("import")})
	if code != 201 {
		t.Fatal(code, m)
	}
	hub := m["id"].(string)
	code, m, _ = r.do("GET", "/app/local/import-sources", nil)
	if code != 200 {
		t.Fatal(code, m)
	}
	code, m, _ = r.do("GET", "/app/local/import-sessions?from=t3code", nil)
	if code != 200 {
		t.Fatal(code, m)
	}
	raw, _ := json.Marshal(m)
	if !strings.Contains(string(raw), "state.sqlite:t:native-id") {
		t.Fatal(m)
	}
	req := map[string]any{"import_source": "t3code", "import_id": "state.sqlite:t:native-id", "cli": "claude", "session_id": "forged", "workdir": t.TempDir(), "display_name": "Forged title", "fork": true}
	code, m, _ = r.do("POST", "/app/hubs/"+hub+"/local-join", req)
	if code != 200 || joins != 1 {
		t.Fatal(code, m, joins)
	}
	if _, e = db.Exec(`UPDATE provider_session_runtime SET resume_cursor_json='{"threadId":"changed-id"}'`); e != nil {
		t.Fatal(e)
	}
	code, m, _ = r.do("POST", "/app/hubs/"+hub+"/local-join", req)
	if code != 400 || joins != 1 {
		t.Fatalf("stale ID was imported: %d %v %d", code, m, joins)
	}
}
