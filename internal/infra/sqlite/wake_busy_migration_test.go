package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

// Upgrading a hub moves wakes kept without a busy policy (skip, the old
// default) to queue, once; wakes that say what they chose, and automations,
// stay as they are.
func TestWakeBusyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO automations (id, name, owner, from_agent, to_agent, body, skip_if_busy, enabled, created_at, updated_at, kind, inputs) VALUES
		('wak_legacy','old','','w','w','n',1,1,1,1,'wake','{"wake_agent_id":"ag1"}'),
		('wak_bare','older','','w','w','n',1,1,1,1,'wake',''),
		('wak_skip','chosen','','w','w','n',1,1,1,1,'wake','{"wake_agent_id":"ag1","wake_busy":"skip"}'),
		('wak_steer','steer','','w','w','n',0,1,1,1,'wake','{"wake_agent_id":"ag1","wake_busy":"steer"}'),
		('aut_1','automation','bob','@console:bob','w','n',1,1,1,1,'','')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // (idempotent: a second open changes nothing)
		db, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		repo := NewAutomationRepo(db)
		for id, want := range map[string][2]any{
			"wak_legacy": {"queue", false}, "wak_bare": {"queue", false},
			"wak_skip": {"skip", true}, "wak_steer": {"steer", false},
		} {
			a, err := repo.Get(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if a.Inputs["wake_busy"] != want[0] || a.SkipIfBusy != want[1] {
				t.Fatalf("%s: busy %q skip %v, want %v", id, a.Inputs["wake_busy"], a.SkipIfBusy, want)
			}
			if id == "wak_legacy" && a.Inputs["wake_agent_id"] != "ag1" {
				t.Fatalf("other inputs kept: %+v", a.Inputs)
			}
		}
		a, err := repo.Get(context.Background(), "aut_1")
		if err != nil || !a.SkipIfBusy || a.Inputs["wake_busy"] != "" {
			t.Fatalf("automation untouched: %+v %v", a, err)
		}
		db.Close()
	}
}
