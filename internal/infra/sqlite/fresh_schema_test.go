package sqlite

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

// These tables predate the additive columns. Existing data must still take
// the upgrade path even though new databases now create those columns directly.
const legacyFreshSchema = `CREATE TABLE IF NOT EXISTS account_quotas (
 owner TEXT NOT NULL,
 machine TEXT NOT NULL,
 provider TEXT NOT NULL,
 profile TEXT NOT NULL,
 snapshot TEXT NOT NULL,
 PRIMARY KEY(owner,machine,provider,profile)
);
CREATE TABLE IF NOT EXISTS agents (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL UNIQUE,
  description  TEXT NOT NULL DEFAULT '',
  capabilities TEXT NOT NULL DEFAULT '[]',
  delivery     TEXT NOT NULL DEFAULT 'pull',
  allow_from   TEXT NOT NULL DEFAULT '[]',
  token_hash   TEXT NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS messages (
  id              TEXT PRIMARY KEY,
  from_agent      TEXT NOT NULL,
  to_agent        TEXT NOT NULL,
  thread_id       TEXT NOT NULL,
  reply_to        TEXT NOT NULL DEFAULT '',
  after           TEXT NOT NULL DEFAULT '',
  type            TEXT NOT NULL,
  body            TEXT NOT NULL,
  status          TEXT NOT NULL,
  attempts        INTEGER NOT NULL DEFAULT 0,
  lease_until     INTEGER NOT NULL DEFAULT 0,
  error           TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS automations (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  owner        TEXT NOT NULL DEFAULT '',
  owner_id     TEXT NOT NULL DEFAULT '',
  from_agent   TEXT NOT NULL,
  to_agent     TEXT NOT NULL,
  project      TEXT NOT NULL DEFAULT '',
  body         TEXT NOT NULL,
  cron         TEXT NOT NULL DEFAULT '',
  tz           TEXT NOT NULL DEFAULT '',
  webhook_hash TEXT NOT NULL DEFAULT '',
  skip_if_busy INTEGER NOT NULL DEFAULT 0,
  enabled      INTEGER NOT NULL DEFAULT 1,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  next_run_at  INTEGER NOT NULL DEFAULT 0,
  last_task    TEXT NOT NULL DEFAULT ''
);`

type schemaColumn struct {
	Name, Type string
	NotNull    int
	Default    sql.NullString
	PK         int
}

func schemaColumns(t *testing.T, db *sql.DB) map[string][]schemaColumn {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]schemaColumn{}
	for _, name := range tables {
		rows, err := db.Query(`SELECT name,type,"notnull",dflt_value,pk FROM pragma_table_info(?) ORDER BY cid`, name)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var c schemaColumn
			if err := rows.Scan(&c.Name, &c.Type, &c.NotNull, &c.Default, &c.PK); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			out[name] = append(out[name], c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

type schemaObject struct {
	Type, Name, Table string
	SQL               sql.NullString
}

func schemaObjects(t *testing.T, db *sql.DB) []schemaObject {
	t.Helper()
	rows, err := db.Query(`SELECT type,name,tbl_name,sql FROM sqlite_master WHERE type IN ('index','trigger') ORDER BY type,name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []schemaObject
	for rows.Next() {
		var x schemaObject
		if err := rows.Scan(&x.Type, &x.Name, &x.Table, &x.SQL); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFreshSchemaMatchesLegacyUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(legacyFreshSchema); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err = raw.Exec(`INSERT INTO agents(id,name,token_hash,created_at) VALUES('agent_legacy','legacy','legacy-hash',1);
 INSERT INTO messages(id,from_agent,to_agent,thread_id,type,body,status,created_at,updated_at) VALUES('legacy-task','legacy','legacy','thread','task','keep this','queued',1,1)`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	fresh, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if got, want := schemaColumns(t, fresh), schemaColumns(t, upgraded); !reflect.DeepEqual(got, want) {
		for name, w := range want {
			if !reflect.DeepEqual(got[name], w) {
				t.Errorf("%s: fresh=%+v upgraded=%+v", name, got[name], w)
			}
		}
	}
	if got, want := schemaObjects(t, fresh), schemaObjects(t, upgraded); !reflect.DeepEqual(got, want) {
		t.Fatalf("fresh/upgraded indexes and triggers differ: got=%+v want=%+v", got, want)
	}
	var body string
	var delivered bool
	var firstAck int64
	if err = upgraded.QueryRow(`SELECT body,ever_delivered,first_acked_at FROM messages WHERE id='legacy-task'`).Scan(&body, &delivered, &firstAck); err != nil {
		t.Fatal(err)
	}
	if body != "keep this" || !delivered || firstAck != -1 {
		t.Fatalf("legacy delivery guard/data changed: %q delivered=%t firstAck=%d", body, delivered, firstAck)
	}
	var reported string
	if err = upgraded.QueryRow(`SELECT runtime FROM agents WHERE id='agent_legacy'`).Scan(&reported); err != nil || reported != "{}" {
		t.Fatalf("legacy agent default: %s %v", reported, err)
	}
}

func BenchmarkOpenFresh(b *testing.B) {
	for b.Loop() {
		db, err := Open(":memory:")
		if err != nil {
			b.Fatal(err)
		}
		if err = db.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

// A deterministic performance guard: fresh tables must not need any of the
// column-adding migrations. It fails on the old bootstrap without a wall clock.
func TestFreshTablesAlreadyContainCurrentColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh.db")
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(schema + agentForkSchema + usageSchema + projectInvitationSchema + pageAttachmentSchema + watchSchema + goalSchema + trackSchema + modelProviderSchema + connectSchema + coordinatorUnlockSchema); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	before := schemaColumns(t, raw)
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	after := schemaColumns(t, migrated)
	for name, cols := range before {
		if !reflect.DeepEqual(cols, after[name]) {
			t.Errorf("fresh %s replays column migrations: %d columns before, %d after", name, len(cols), len(after[name]))
		}
	}
}
