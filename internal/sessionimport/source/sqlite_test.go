package source

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotIsReadOnlyAndCleaned(t *testing.T) {
	p := filepath.Join(t.TempDir(), "original.sqlite")
	db, e := sql.Open("sqlite", p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE items(id INTEGER); INSERT INTO items VALUES(1)"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	frozen, clean, e := Snapshot(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	defer clean()
	var seq int
	var name, path string
	if e = frozen.QueryRow("PRAGMA database_list").Scan(&seq, &name, &path); e != nil {
		t.Fatal(e)
	}
	if path == p {
		t.Fatal("opened original")
	}
	if _, e = frozen.Exec("INSERT INTO items VALUES(2)"); e == nil {
		t.Fatal("snapshot was writable")
	}
	clean()
	if _, e = os.Stat(filepath.Dir(path)); !os.IsNotExist(e) {
		t.Fatalf("temporary copy remained: %v", e)
	}
}

func TestSnapshotDSNKeepsDriveLetterAndEscapesPath(t *testing.T) {
	for _, path := range []string{"C:/Users/a folder/state#?.sqlite", "/tmp/a folder/state#?.sqlite"} {
		u, e := url.Parse(snapshotDSN(path))
		if e != nil {
			t.Fatal(e)
		}
		if u.Host != "" || u.Query().Get("mode") != "ro" || u.Query().Get("_pragma") != "query_only(1)" {
			t.Fatalf("invalid read-only URI: %s", u)
		}
		want := path
		if path[0] == 'C' {
			want = "/" + path
		}
		if u.Path != want {
			t.Fatalf("path changed: %q want %q", u.Path, want)
		}
	}
}
