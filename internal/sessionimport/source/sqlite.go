package source

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Snapshot never opens the original with SQLite: even a read-only connection
// can create a shared-memory file. Only stable, regular DB/WAL/SHM copies are
// opened. A busy writer is reported instead of guessing at a torn snapshot.
func Snapshot(ctx context.Context, path string) (*sql.DB, func(), error) {
	dir, err := os.MkdirTemp("", "myco-session-import-*")
	if err != nil {
		return nil, nil, err
	}
	clean := func() { _ = os.RemoveAll(dir) }
	fail := func(e error) (*sql.DB, func(), error) { clean(); return nil, nil, e }
	for attempt := 0; attempt < 3; attempt++ {
		before := make([]os.FileInfo, 3)
		suffixes := []string{"", "-wal", "-shm"}
		for i, s := range suffixes {
			st, e := os.Lstat(path + s)
			if os.IsNotExist(e) && i > 0 {
				_ = os.Remove(filepath.Join(dir, "state.sqlite") + s)
				continue
			}
			if e != nil {
				return fail(e)
			}
			if !st.Mode().IsRegular() {
				return fail(fmt.Errorf("source database files must be regular files"))
			}
			before[i] = st
			in, e := os.Open(path + s)
			if e != nil {
				return fail(e)
			}
			out, e := os.OpenFile(filepath.Join(dir, "state.sqlite")+s, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if e != nil {
				in.Close()
				return fail(e)
			}
			_, e = io.Copy(out, in)
			ce := out.Close()
			in.Close()
			if e != nil {
				return fail(e)
			}
			if ce != nil {
				return fail(ce)
			}
		}
		stable := true
		for i, s := range suffixes {
			st, e := os.Lstat(path + s)
			if before[i] == nil {
				if !os.IsNotExist(e) {
					stable = false
				}
				continue
			}
			if e != nil || !os.SameFile(before[i], st) || st.Size() != before[i].Size() || !st.ModTime().Equal(before[i].ModTime()) {
				stable = false
			}
		}
		if !stable {
			continue
		}
		db, e := sql.Open("sqlite", snapshotDSN(filepath.Join(dir, "state.sqlite")))
		if e != nil {
			return fail(e)
		}
		db.SetMaxOpenConns(1)
		var check string
		e = db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check)
		if e != nil || check != "ok" {
			db.Close()
			return fail(fmt.Errorf("cannot read a consistent database copy; close the source app and try again"))
		}
		return db, func() { db.Close(); clean() }, nil
	}
	return fail(fmt.Errorf("source database is changing; close the source app and try again"))
}

func Columns(ctx context.Context, db *sql.DB, table string, required ...string) bool {
	// table is a compile-time name supplied by a reader, never user input.
	rows, err := db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &notnull, &def, &pk) != nil {
			return false
		}
		got[name] = true
	}
	if rows.Err() != nil {
		return false
	}
	for _, n := range required {
		if !got[n] {
			return false
		}
	}
	return len(got) > 0
}

func snapshotDSN(path string) string {
	uriPath := filepath.ToSlash(path)
	// Without this slash a Windows drive letter becomes a URI authority.
	if len(uriPath) >= 3 && uriPath[1] == ':' && uriPath[2] == '/' {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	return u.String() + "?mode=ro&_pragma=query_only(1)"
}
