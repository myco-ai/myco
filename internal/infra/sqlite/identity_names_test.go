package sqlite_test

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestIdentityNamesAtomicWrites(t *testing.T) {
	for _, tc := range []struct{ name, setup, write string }{
		{"agent-insert", `INSERT INTO members(id,name,role,created_at) VALUES ('m','Person','member',0)`, `INSERT INTO agents(id,name,token_hash,created_at) VALUES ('a','person','t',0)`},
		{"agent-rename", `INSERT INTO members(id,name,role,created_at) VALUES ('m','Person','member',0); INSERT INTO agents(id,name,token_hash,created_at) VALUES ('a','bot','t',0)`, `UPDATE agents SET name='person' WHERE id='a'`},
		{"alias-insert", `INSERT INTO members(id,name,role,created_at) VALUES ('m','Person','member',0)`, `INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('person','bot',0,0)`},
		{"alias-rename", `INSERT INTO members(id,name,role,created_at) VALUES ('m','Person','member',0); INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('old','bot',0,0)`, `UPDATE aliases SET name='person' WHERE name='old'`},
		{"member-insert-agent", `INSERT INTO agents(id,name,token_hash,created_at) VALUES ('a','Bot','t',0)`, `INSERT INTO members(id,name,role,created_at) VALUES ('m','bot','member',0)`},
		{"member-insert-alias", `INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('Bot','target',0,0)`, `INSERT INTO members(id,name,role,created_at) VALUES ('m','bot','member',0)`},
		{"member-rename-agent", `INSERT INTO agents(id,name,token_hash,created_at) VALUES ('a','Bot','t',0); INSERT INTO members(id,name,role,created_at) VALUES ('m','person','member',0)`, `UPDATE members SET name='bot' WHERE id='m'`},
		{"member-rename-alias", `INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('Bot','target',0,0); INSERT INTO members(id,name,role,created_at) VALUES ('m','person','member',0)`, `UPDATE members SET name='bot' WHERE id='m'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMem(t)
			if _, err := db.Exec(tc.setup); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(tc.write); err == nil || !strings.Contains(err.Error(), "identity_name_conflict") {
				t.Fatalf("write bypassed namespace guard: %v", err)
			}
		})
	}
}

func TestIdentityNamesConcurrentConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db1, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db1.Close()
	db2, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	ctx := context.Background()
	for _, alias := range []bool{false, true} {
		name := "bot"
		if alias {
			name = "bot-alias"
		}
		agent := newAgent(t, name, "t", domain.AgentSpec{})
		start := make(chan struct{})
		results := make(chan error, 2)
		go func() {
			<-start
			results <- sqlite.NewMemberRepo(db1).Create(ctx, &domain.Member{ID: "m-" + name, Name: strings.ToUpper(name), Role: domain.RoleMember, CreatedAt: t0})
		}()
		go func() {
			<-start
			if alias {
				results <- sqlite.NewAliasRepo(db2).Set(ctx, &domain.Alias{Name: domain.AgentName(name), Target: "target", CreatedAt: t0, UpdatedAt: t0})
			} else {
				results <- sqlite.NewAgentRepo(db2).Create(ctx, agent)
			}
		}()
		close(start)
		wins, conflicts := 0, 0
		for i := 0; i < 2; i++ {
			err := <-results
			if err == nil {
				wins++
			} else if domain.IsCode(err, domain.CodeConflict) {
				conflicts++
			} else {
				t.Fatalf("unexpected concurrent error: %v", err)
			}
		}
		if wins != 1 || conflicts != 1 {
			t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
		}
	}
}

func dropIdentityTriggers(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND sql LIKE '%identity_name_conflict%'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if _, err := db.Exec(`DROP TRIGGER ` + n); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIdentityNamesLegacyMigrationWarnsWithoutRenaming(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	dropIdentityTriggers(t, db)
	_, err = db.Exec(`INSERT INTO members(id,name,role,created_at) VALUES ('m','Person','owner',0);
		INSERT INTO agents(id,name,token_hash,created_at) VALUES ('a','person','t',0),('b','target','u',0);
		INSERT INTO aliases(name,target,created_at,updated_at) VALUES ('PERSON','target',0,0);`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatalf("legacy collisions must not prevent startup: %v", err)
	}
	defer db.Close()
	var buf bytes.Buffer
	sqlite.WarnIdentityNameCollisions(context.Background(), db, slog.New(slog.NewTextHandler(&buf, nil)))
	if strings.Count(buf.String(), "plain audit names are ambiguous") != 2 || !strings.Contains(buf.String(), "kind=agent") || !strings.Contains(buf.String(), "kind=alias") {
		t.Fatalf("missing legacy warnings: %s", buf.String())
	}
	var member, agent, alias string
	if err := db.QueryRow(`SELECT (SELECT name FROM members WHERE id='m'),(SELECT name FROM agents WHERE id='a'),(SELECT name FROM aliases)`).Scan(&member, &agent, &alias); err != nil {
		t.Fatal(err)
	}
	if member != "Person" || agent != "person" || alias != "PERSON" {
		t.Fatalf("legacy data renamed: %q %q %q", member, agent, alias)
	}
	if _, err := db.Exec(`UPDATE members SET display_name='new' WHERE id='m'; UPDATE agents SET description='new' WHERE id='a'`); err != nil {
		t.Fatalf("unrelated legacy update failed: %v", err)
	}
	if _, err := db.Exec(`UPDATE members SET name='person-new' WHERE id='m'`); err != nil {
		t.Fatalf("operator cannot resolve collision: %v", err)
	}
	buf.Reset()
	sqlite.WarnIdentityNameCollisions(context.Background(), db, slog.New(slog.NewTextHandler(&buf, nil)))
	if buf.Len() != 0 {
		t.Fatalf("resolved collision still warned: %s", buf.String())
	}
}
