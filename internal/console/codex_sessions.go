package console

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/sessionimport/source"
)

type codexStoredSession struct {
	session LocalSession
	path    string
}

// New Codex versions keep current titles and recency in a versioned SQLite
// index, and can compress inactive rollouts. Read metadata only, from a private
// snapshot: opening the original SQLite/WAL must not modify the source app.
// A missing, busy or incompatible index leaves legacy discovery available.
func codexStoredSessions(home string) []codexStoredSession {
	paths, _ := filepath.Glob(filepath.Join(home, "state_*.sqlite"))
	version := func(path string) int {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "state_"), ".sqlite"))
		return n
	}
	sort.Slice(paths, func(i, j int) bool { return version(paths[i]) > version(paths[j]) })
	paths = append(paths, filepath.Join(home, "state.sqlite"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		db, clean, err := source.Snapshot(ctx, path)
		if err != nil {
			continue
		}
		sessions, ok := readCodexStoredSessions(ctx, db, home)
		clean()
		if ok {
			return sessions
		}
	}
	return nil
}

func readCodexStoredSessions(ctx context.Context, db *sql.DB, home string) ([]codexStoredSession, bool) {
	if !source.Columns(ctx, db, "threads", "id", "cwd", "title", "updated_at", "rollout_path") {
		return nil, false
	}
	column := func(name, fallback string) string {
		if source.Columns(ctx, db, "threads", name) {
			return "COALESCE(" + name + "," + fallback + ")"
		}
		return fallback
	}
	title := column("name", "''")
	query := fmt.Sprintf(`SELECT id,cwd,COALESCE(NULLIF(%s,''),title,''),updated_at,rollout_path,%s,%s
  FROM threads WHERE %s=0 ORDER BY updated_at DESC LIMIT %d`, title, column("source", "''"), column("originator", "''"), column("archived", "0"), filesMax)
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	var out []codexStoredSession
	for rows.Next() {
		var id, cwd, title, path, origin, kind string
		var updated int64
		if rows.Scan(&id, &cwd, &title, &updated, &path, &kind, &origin) != nil {
			return nil, false
		}
		// The index must refer to a real native rollout in this Codex home. The
		// filename/path alone is not allowed to introduce arbitrary external files.
		if id == "" || cwd == "" || !filepath.IsAbs(path) {
			continue
		}
		rel, err := filepath.Rel(filepath.Join(home, "sessions"), path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if !strings.HasSuffix(path, "-"+id+".jsonl") {
			continue
		}
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			st, err = os.Stat(path + ".zst")
		}
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		active := time.Unix(updated, 0)
		out = append(out, codexStoredSession{path: path, session: LocalSession{
			CLI: "codex", SessionID: id, Workdir: cwd, Title: shorten(title), LastActive: active,
			Auto: kind == "exec" || origin == "codex_exec" || strings.HasPrefix(kind, "{"),
		}})
	}
	return out, rows.Err() == nil
}
