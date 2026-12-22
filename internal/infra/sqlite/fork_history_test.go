package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestForkHistoryLegacyMigrationAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(legacyFreshSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO agents(id,name,token_hash,created_at) VALUES('copy-id','copy','copy-token',1)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.ForkHistory{TargetID: "copy-id", MachineID: "machine", SourceID: "source-id", SourceName: "source", SourceDisplayName: "original display", CopiedAt: time.UnixMilli(123456).UTC()}
	if err := NewForkHistoryRepo(db).Create(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := NewForkHistoryRepo(db).Get(context.Background(), want.TargetID)
	if err != nil || got == nil || *got != want {
		t.Fatalf("%+v %v", got, err)
	}
	// Ordinary profile/binding updates never rewrite the separate provenance.
	ar := NewAgentRepo(db)
	a, err := ar.Get(context.Background(), "copy")
	if err != nil {
		t.Fatal(err)
	}
	a.Binding.SessionID = "real-session-after-first-task"
	a.DisplayName = "renamed"
	if err := ar.Save(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	got, err = NewForkHistoryRepo(db).Get(context.Background(), want.TargetID)
	if err != nil || *got != want {
		t.Fatal(got, err)
	}
	if err := NewForkHistoryRepo(db).Create(context.Background(), domain.ForkHistory{TargetID: "missing"}); !domain.IsCode(err, domain.CodeInvalidState) {
		t.Fatal("missing target accepted", err)
	}
}
