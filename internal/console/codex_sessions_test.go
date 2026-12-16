package console_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/console"
)

func codexIndex(t *testing.T, home, name string) *sql.DB {
	t.Helper()
	root := filepath.Join(home, ".codex")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`PRAGMA journal_mode=WAL; CREATE TABLE threads(id TEXT PRIMARY KEY,cwd TEXT,title TEXT,name TEXT,updated_at INTEGER,rollout_path TEXT,source TEXT,originator TEXT,archived INTEGER)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func indexCodex(t *testing.T, db *sql.DB, home, work, id, name, kind string, updated time.Time, compressed bool) string {
	t.Helper()
	p := filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-time-"+id+".jsonl")
	file := p
	if compressed {
		file += ".zst"
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	// Deliberately not a transcript. Listing indexed sessions must read only
	// metadata, never decompress or inspect the person's conversation body.
	if err := os.WriteFile(file, []byte("not conversation content"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO threads VALUES(?,?,?,?,?,?,?,?,0)`, id, work, "Generated title", name, updated.Unix(), p, kind, "Codex Desktop"); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLocalSessionsCodexDesktopIndexAndCompressedHistory(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home, work := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	db := codexIndex(t, home, "state_5.sqlite")
	p := indexCodex(t, db, home, work, "desktop", "新桌面会话标题", "vscode", now.Add(-time.Minute), true)
	indexCodex(t, db, home, work, "terminal", "Terminal renamed", "cli", now.Add(-2*time.Minute), false)
	indexCodex(t, db, home, work, "script", "Script", "exec", now.Add(-3*time.Minute), true)
	indexCodex(t, db, home, work, "old", "Old", "vscode", now.Add(-181*24*time.Hour), true)
	indexCodex(t, db, home, work, "archived", "Archived", "vscode", now, true)
	if _, err := db.Exec(`UPDATE threads SET archived=1 WHERE id='archived'`); err != nil {
		t.Fatal(err)
	}
	writeLines(t, filepath.Join(home, ".codex", "session_index.jsonl"), map[string]any{"id": "desktop", "thread_name": "Stale title"})
	l := &console.Local{Home: home}
	got := l.LocalSessions(now)
	if len(got) != 3 || got[0].SessionID != "desktop" || got[0].Title != "新桌面会话标题" || got[0].Auto || got[0].Workdir != work || !got[0].LastActive.Equal(now.Add(-time.Minute)) || !got[2].Auto {
		t.Fatalf("sessions: %+v", got)
	}
	// No UI-run cache or stale JSONL index can mask a rename committed to WAL.
	if _, err := db.Exec(`UPDATE threads SET name='Renamed again' WHERE id='desktop'`); err != nil {
		t.Fatal(err)
	}
	got = l.LocalSessions(now)
	if got[0].Title != "Renamed again" {
		t.Fatalf("rename: %+v", got[0])
	}
	// The source app still owns the compressed rollout; discovery created no
	// uncompressed copy, and a missing native history isn't offered to import.
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("uncompressed history created: %v", err)
	}
	if err := os.Remove(p + ".zst"); err != nil {
		t.Fatal(err)
	}
	for _, s := range l.LocalSessions(now) {
		if s.SessionID == "desktop" {
			t.Fatal("missing rollout listed")
		}
	}
}

func TestLocalSessionsCodexIndexFallbackAndVersion(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home, work := t.TempDir(), t.TempDir()
	now := time.Now()
	old := codexIndex(t, home, "state_9.sqlite")
	indexCodex(t, old, home, work, "old-index", "Old index", "vscode", now, true)
	latest := codexIndex(t, home, "state_10.sqlite")
	indexCodex(t, latest, home, work, "new-index", "New index", "vscode", now, true)
	if err := os.WriteFile(filepath.Join(home, ".codex", "state_11.sqlite"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	got := (&console.Local{Home: home}).LocalSessions(now)
	if len(got) != 1 || got[0].SessionID != "new-index" {
		t.Fatalf("version/fallback: %+v", got)
	}
	// A legacy home still works when its only index is unsupported or corrupt.
	legacy := t.TempDir()
	os.MkdirAll(filepath.Join(legacy, ".codex"), 0700)
	os.WriteFile(filepath.Join(legacy, ".codex", "state_5.sqlite"), []byte("broken"), 0600)
	writeLines(t, filepath.Join(legacy, ".codex", "sessions", "2026", "12", "15", "rollout-legacy.jsonl"), map[string]any{"type": "session_meta", "payload": map[string]any{"id": "legacy", "cwd": work}})
	got = (&console.Local{Home: legacy}).LocalSessions(now)
	if len(got) != 1 || got[0].SessionID != "legacy" {
		t.Fatalf("legacy: %+v", got)
	}
}

func TestLocalSessionsCodexIndexRejectsExternalHistory(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home, work := t.TempDir(), t.TempDir()
	db := codexIndex(t, home, "state_5.sqlite")
	p := indexCodex(t, db, home, work, "external", "External", "vscode", time.Now(), true)
	if _, err := db.Exec(`UPDATE threads SET rollout_path=? WHERE id='external'`, filepath.Join(work, filepath.Base(p))); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(work, filepath.Base(p)+".zst"), []byte("external"), 0600)
	if got := (&console.Local{Home: home}).LocalSessions(time.Now()); len(got) != 0 {
		t.Fatalf("external: %+v", got)
	}
}

func TestLocalSessionsCodexIndexOlderSchemaAndConfiguredHome(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home, work, configured := t.TempDir(), t.TempDir(), t.TempDir()
	db := codexIndex(t, configured, "state_5.sqlite")
	indexCodex(t, db, configured, work, "configured", "Desktop rename", "vscode", time.Now(), true)
	// Older state databases do not have the explicit name or originator columns.
	for _, col := range []string{"name", "originator"} {
		if _, err := db.Exec("ALTER TABLE threads DROP COLUMN " + col); err != nil {
			t.Fatal(err)
		}
	}
	l := &console.Local{Home: home, ShellEnv: func() []string { return []string{"CODEX_HOME=" + filepath.Join(configured, ".codex")} }}
	got := l.LocalSessions(time.Now())
	if len(got) != 1 || got[0].SessionID != "configured" || got[0].Title != "Generated title" || got[0].Auto {
		t.Fatalf("older schema/configured home: %+v", got)
	}
}
