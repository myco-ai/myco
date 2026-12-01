package cli

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestProviderCacheInvalidatesLocalEditsAndWAL(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "CC_SWITCH_DIR"} {
		t.Setenv(k, home)
	}
	for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL", "OPENAI_BASE_URL"} {
		t.Setenv(k, "")
	}
	file := filepath.Join(home, "provider.env")
	write := func(path, body string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(file, "ANTHROPIC_API_KEY=first\n")
	resolve := cachedProviderResolver("claude")
	first := resolve("", file)
	same := resolve("", file)
	if first.settings == nil || first.settings != same.settings {
		t.Fatal("unchanged material was not cached")
	}
	old, _ := os.Stat(file)
	replacement := file + ".new"
	write(replacement, "ANTHROPIC_API_KEY=other\n")
	if e := os.Chtimes(replacement, old.ModTime(), old.ModTime()); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(replacement, file); e != nil {
		t.Fatal(e)
	}
	if got := resolve("", file); got.settings.Env["ANTHROPIC_API_KEY"] != "other" {
		t.Fatal("atomic same-size/same-time replacement reused old key")
	}
	db, e := sql.Open("sqlite", filepath.Join(home, "cc-switch.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`PRAGMA journal_mode=WAL`, `CREATE TABLE providers (id TEXT, app_type TEXT, name TEXT, settings_config TEXT, created_at INTEGER, sort_index INTEGER, is_current BOOLEAN)`, `INSERT INTO providers VALUES ('p','claude','demo','{"env":{"ANTHROPIC_API_KEY":"key-a"}}',0,0,1)`} {
		if _, e := db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	if got := resolve("cc-switch:p", file); got.settings.Env["ANTHROPIC_API_KEY"] != "key-a" {
		t.Fatal("pin was not resolved")
	}
	if _, e := db.Exec(`UPDATE providers SET settings_config='{"env":{"ANTHROPIC_API_KEY":"key-b"}}' WHERE id='p'`); e != nil {
		t.Fatal(e)
	}
	if got := resolve("cc-switch:p", file); got.settings.Env["ANTHROPIC_API_KEY"] != "key-b" {
		t.Fatal("uncheckpointed WAL edit reused old key")
	}
}
