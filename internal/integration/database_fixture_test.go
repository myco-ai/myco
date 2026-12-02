package integration_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

var emptyDatabase []byte

// Service acceptance needs independent, durable databases, not hundreds of
// identical schema commits per case. Build the real schema once, checkpoint it
// by closing the last connection, then copy only empty tables into each case.
// SQLite's own migration tests still exercise new and legacy files directly.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "myco-integration-schema-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	path := filepath.Join(dir, "empty.db")
	started := time.Now()
	db, err := sqlite.Open(path)
	if err == nil {
		// Each Hub must generate its own private quota key, even in fixtures.
		_, err = db.Exec(`DELETE FROM quota_account_secret`)
		if closeErr := db.Close(); err == nil {
			err = closeErr
		}
	}
	if err == nil {
		emptyDatabase, err = os.ReadFile(path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "prepare integration schema:", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "integration schema preparation: %s\n", time.Since(started))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func seedDatabase(t *testing.T, path string) {
	t.Helper()
	if path == ":memory:" {
		return
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return // A restarted Hub must retain its existing database and WAL.
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(emptyDatabase)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestHubDatabaseFixturesAreIndependent(t *testing.T) {
	first := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	second := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	first.register(api.RegisterRequest{Name: "only-first"})
	if _, err := second.admin().GetAgent(t.Context(), "only-first"); err == nil {
		t.Fatal("fixture databases share agents")
	}
	key := func(path string) []byte {
		t.Helper()
		db, err := sqlite.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var value []byte
		if err := db.QueryRow(`SELECT secret FROM quota_account_secret WHERE id=1`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if bytes.Equal(key(first.db), key(second.db)) {
		t.Fatal("fixture databases share a private quota key")
	}
	first.stop()
	restarted := startHub(t, first.db, app.DefaultMessagePolicy())
	if _, err := restarted.admin().GetAgent(t.Context(), "only-first"); err != nil {
		t.Fatal("seeding overwrote the restarted database:", err)
	}
}
