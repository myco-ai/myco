package t3code

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/sessionimport/source"
)

// These column sets come from upstream migrations 004, 005 and 055, rather
// than inventing a database that only matches the reader's output.
const projectsDDL = `CREATE TABLE projection_projects (project_id TEXT PRIMARY KEY,title TEXT NOT NULL,workspace_root TEXT NOT NULL,default_model TEXT,scripts_json TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,deleted_at TEXT);`
const legacyDDL = `CREATE TABLE projection_threads(thread_id TEXT PRIMARY KEY,project_id TEXT NOT NULL,title TEXT NOT NULL,model TEXT NOT NULL,branch TEXT,worktree_path TEXT,latest_turn_id TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,deleted_at TEXT);
CREATE TABLE provider_session_runtime(thread_id TEXT PRIMARY KEY,provider_name TEXT NOT NULL,adapter_key TEXT NOT NULL,runtime_mode TEXT NOT NULL DEFAULT 'full-access',status TEXT NOT NULL,last_seen_at TEXT NOT NULL,resume_cursor_json TEXT,runtime_payload_json TEXT);`
const modernDDL = `CREATE TABLE orchestration_v2_projection_threads(thread_id TEXT PRIMARY KEY,project_id TEXT NOT NULL,title TEXT NOT NULL,default_provider TEXT NOT NULL,runtime_mode TEXT NOT NULL,interaction_mode TEXT NOT NULL,active_provider_thread_id TEXT,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,archived_at TEXT,deleted_at TEXT,payload_json TEXT NOT NULL);
CREATE TABLE orchestration_v2_projection_provider_threads(provider_thread_id TEXT PRIMARY KEY,thread_id TEXT,owner_node_id TEXT,provider TEXT NOT NULL,provider_session_id TEXT,status TEXT NOT NULL,first_run_ordinal INTEGER,last_run_ordinal INTEGER,updated_at TEXT NOT NULL,payload_json TEXT NOT NULL);
CREATE TABLE orchestration_v2_projection_provider_sessions(provider_session_id TEXT PRIMARY KEY,thread_id TEXT,provider TEXT NOT NULL,status TEXT NOT NULL,model TEXT,updated_at TEXT NOT NULL,payload_json TEXT NOT NULL);`
const at = "2026-11-01T12:00:00Z"

func fixture(t *testing.T, v2 bool) (string, *sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	ddl := projectsDDL
	if v2 {
		ddl += modernDDL
	} else {
		ddl += legacyDDL
	}
	if _, e = db.Exec(ddl); e != nil {
		t.Fatal(e)
	}
	cwd := t.TempDir()
	_, e = db.Exec(`INSERT INTO projection_projects VALUES('p','Project',?,NULL,'[]',?,?,NULL)`, cwd, at, at)
	if e != nil {
		t.Fatal(e)
	}
	return path, db, cwd
}
func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.Exec(q, args...); e != nil {
		t.Fatal(e)
	}
}
func addLegacy(t *testing.T, db *sql.DB, id, provider, cursor, cwd string) {
	exec(t, db, `INSERT INTO projection_threads VALUES(?,'p',?,'model',NULL,?,NULL,?,?,NULL)`, id, "Fix "+id, cwd, at, at)
	exec(t, db, `INSERT INTO provider_session_runtime VALUES(?,?,?,'full-access','stopped',?,?,?)`, id, provider, provider, at, cursor, `{}`)
}
func TestReadLegacyAndSourceUntouched(t *testing.T) {
	p, db, cwd := fixture(t, false)
	addLegacy(t, db, "codex", "codex", `{"threadId":"native-codex"}`, cwd)
	addLegacy(t, db, "claude", "claudeAgent", `{"sessionId":"native-claude"}`, cwd)
	addLegacy(t, db, "unknown", "cursor", `{"threadId":"other"}`, cwd)
	addLegacy(t, db, "broken", "codex", `{"bogus":"not-a-session"}`, cwd)
	addLegacy(t, db, "missing", "codex", `{"threadId":"missing"}`, filepath.Join(cwd, "gone"))
	// Leave the writer open in WAL mode: the importer must see committed WAL
	// rows while byte-for-byte preserving the original database and sidecars.
	exec(t, db, "PRAGMA journal_mode=WAL")
	exec(t, db, `UPDATE projection_threads SET title='New title' WHERE thread_id='codex'`)
	paths := []string{p, p + "-wal", p + "-shm"}
	before := map[string][]byte{}
	for _, p := range paths {
		b, e := os.ReadFile(p)
		if e == nil {
			before[p] = b
		}
	}
	got, e := Read(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if len(got) != 5 {
		t.Fatalf("rows: %+v", got)
	}
	by := map[string]source.Conversation{}
	for _, r := range got {
		by[r.ID] = r
	}
	c := by["state.sqlite:codex:native-codex"]
	if c.Title != "New title" || c.Workdir != cwd || c.Harness != "codex" || c.SessionID != "native-codex" || !c.Forkable || c.Unsupported != "" {
		t.Fatalf("codex: %+v", c)
	}
	if c := by["state.sqlite:claude:native-claude"]; c.Harness != "claude" || c.Unsupported != "" {
		t.Fatalf("claude: %+v", c)
	}
	for _, r := range got {
		if r.Provider == "cursor" || strings.Contains(r.ID, ":broken:") || strings.Contains(r.ID, ":missing:") {
			if r.Unsupported == "" {
				t.Fatalf("must be unavailable: %+v", r)
			}
		}
	}
	for p, b := range before {
		after, e := os.ReadFile(p)
		if e != nil || string(b) != string(after) {
			t.Fatalf("source modified: %s", p)
		}
	}
}
func TestReadModernNativeRefs(t *testing.T) {
	p, db, cwd := fixture(t, true)
	payload, _ := json.Marshal(map[string]any{"cwd": cwd})
	exec(t, db, `INSERT INTO orchestration_v2_projection_provider_sessions VALUES('provider-session','t','codex','ready',NULL,?,?)`, at, string(payload))
	exec(t, db, `INSERT INTO orchestration_v2_projection_provider_threads VALUES('provider-thread','t',NULL,'codex','provider-session','idle',1,1,?,?)`, at, `{"driver":"codex","nativeThreadRef":{"driver":"codex","nativeId":"native-id","strength":"strong"}}`)
	exec(t, db, `INSERT INTO orchestration_v2_projection_threads VALUES('t','p','Modern','codex','full-access','default','provider-thread',?,?,NULL,NULL,'{}')`, at, at)
	// Migrated transcripts lack native references and must never start blank.
	exec(t, db, `INSERT INTO orchestration_v2_projection_threads VALUES('migrated','p','Migrated','codex','full-access','default',NULL,?,?,NULL,NULL,'{}')`, at, at)
	rows, e := Read(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, r := range rows {
		if r.Title == "Modern" && (r.SessionID != "native-id" || r.Workdir != cwd || r.Unsupported != "") {
			t.Fatalf("native ref: %+v", r)
		}
		if r.Title == "Migrated" && r.Unsupported == "" {
			t.Fatal("migrated transcript became a resumable session")
		}
	}
}
func TestUnknownLayoutAndSymlinks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.sqlite")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	exec(t, db, `CREATE TABLE unrelated(id TEXT)`)
	db.Close()
	if _, e = Read(context.Background(), p); e == nil || !strings.Contains(e.Error(), "unknown t3code") {
		t.Fatal(e)
	}
	link := filepath.Join(t.TempDir(), "link.sqlite")
	if os.Symlink(p, link) == nil {
		if _, e = Read(context.Background(), link); e == nil {
			t.Fatal("followed a source symlink")
		}
	}
}

func TestUnknownModernLayoutDoesNotFallBackToStaleLegacy(t *testing.T) {
	p, db, cwd := fixture(t, false)
	addLegacy(t, db, "old", "codex", `{"threadId":"old-native"}`, cwd)
	exec(t, db, `CREATE TABLE orchestration_v2_projection_threads(thread_id TEXT)`)
	if _, e := Read(context.Background(), p); e == nil {
		t.Fatal("unknown modern schema fell back to stale legacy data")
	}
}

func TestNativeRefMustMatchDriverAndBeStrong(t *testing.T) {
	for _, ref := range []string{`{"driver":"claudeAgent","nativeId":"native-id","strength":"strong"}`, `{"driver":"codex","nativeId":"native-id","strength":"weak"}`} {
		p, db, _ := fixture(t, true)
		exec(t, db, `INSERT INTO orchestration_v2_projection_provider_threads VALUES('pt','t',NULL,'codex',NULL,'idle',1,1,?,?)`, at, `{"driver":"codex","nativeThreadRef":`+ref+`}`)
		exec(t, db, `INSERT INTO orchestration_v2_projection_threads VALUES('t','p','Unsupported reference','codex','full-access','default','pt',?,?,NULL,NULL,'{}')`, at, at)
		rows, e := Read(context.Background(), p)
		if e != nil {
			t.Fatal(e)
		}
		if len(rows) != 1 || rows[0].Unsupported == "" {
			t.Fatalf("accepted uncertain reference: %+v", rows)
		}
	}
}
