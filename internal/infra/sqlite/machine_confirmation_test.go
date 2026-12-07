package sqlite

import (
	"path/filepath"
	"testing"
)

// Upgrading a hub keeps the owner each computer joined with as confirmed,
// and a transfer made by an administrator before the upgrade unconfirmed.
func TestMachineConfirmationMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE machines DROP COLUMN confirmed_owner`,
		`ALTER TABLE machines DROP COLUMN node_id`,
		`INSERT INTO enrollments (id, token_hash, name_prefix, created_at, owner, kind) VALUES ('enr_a','ha','a-',1,'alice','machine'),('enr_b','hb','b-',1,'bob','machine'),('enr_f','hf','f-',1,'frank','machine'),('enr_x','hx','x-',1,'mallory','machine')`,
		`INSERT INTO agents (id, name, token_hash, created_at, last_seen_at, harness, machine_id, enrolled_by) VALUES
		 ('ag1','a-machine','t1',1,1,'machine','mch_a','enr_a'),
		 ('ag2','b-machine','t2',1,1,'machine','mch_b','enr_b'),
		 ('ag3','b-rev','t3',1,1,'claude','mch_b','enr_b'),
		 ('ag4','f-machine','t4',1,5,'machine','mch_f','enr_f'),
		 ('ag5','f2-machine','t5',1,7,'machine','mch_f','enr_f'),
		 ('ag6','x-machine','t6',1,9,'machine','mch_f','enr_x'),
		 ('ag7','x2-machine','t7',1,1,'machine','mch_h','enr_x')`,
		`INSERT INTO machines (id, fingerprint_hash, name, created_at, owner) VALUES
		 ('mch_a','fa','a',1,'mallory'),
		 ('mch_b','fb','b',1,'bob'),
		 ('mch_c','fc','c',1,'carol'),
		 ('mch_d','fd','d',1,'dave'),
		 ('mch_e','fe','e',1,''),
		 ('mch_f','ff','f',1,'frank'),
		 ('mch_g','fg','g-renamed',1,'gina'),
		 ('mch_h','fh','h',1,'hank')`,
		`INSERT INTO audit_log (id, at, action, target) VALUES ('au1',1,'machine.owner','c'),('au2',1,'machine.owner','mch_g'),('au3',1,'machine.owner','a')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	// The handle reopened below must be closed too: Windows cannot remove
	// the temporary folder while the database file is still open.
	defer func() { db.Close() }()
	want := map[string][2]string{
		// Moved to mallory by an administrator: unconfirmed, and its node
		// (alice's link) is not trusted with mallory's machine.
		"mch_a": {"alice", ""},
		"mch_b": {"bob", "ag2"},
		"mch_c": {"", ""}, // transferred (audit), join owner unknown
		"mch_d": {"dave", ""},
		"mch_e": {"", ""},
		// Several nodes: the one seen last among those of the owner's link;
		// mallory's, seen later still, is not one.
		"mch_f": {"frank", "ag5"},
		"mch_g": {"", ""}, // transferred (audit by id), renamed since
		// Only another person's node bound, no transfer on record.
		"mch_h": {"", ""},
	}
	rows, err := db.Query(`SELECT id, confirmed_owner, node_id FROM machines`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var id string
		var got [2]string
		if err := rows.Scan(&id, &got[0], &got[1]); err != nil {
			t.Fatal(err)
		}
		if got != want[id] {
			t.Errorf("%s: got %v, want %v", id, got, want[id])
		}
		n++
	}
	rows.Close()
	if n != len(want) {
		t.Fatalf("%d machines", n)
	}
	// Opening again does not redo it.
	if _, err := db.Exec(`UPDATE machines SET confirmed_owner='mallory' WHERE id='mch_a'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	var c string
	if err := db.QueryRow(`SELECT confirmed_owner FROM machines WHERE id='mch_a'`).Scan(&c); err != nil || c != "mallory" {
		t.Fatalf("migrated twice: %q %v", c, err)
	}
}

// A database from a preview of this change has confirmed_owner but no
// node_id: opening it adds node_id.
func TestMachineConfirmationMigrationFromPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE machines DROP COLUMN node_id`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('machines') WHERE name='node_id'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("node_id: %d %v", n, err)
	}
}
