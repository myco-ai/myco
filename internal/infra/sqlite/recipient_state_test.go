package sqlite

import (
	"reflect"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestRecipientStateMatchesGlobalCountersAndActivity(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fixtures := []struct {
		id, to, status, after, asking string
		updated, active               int64
	}{
		{"running-parent", "other", "acked", "", "", 100, 200},
		{"finished-parent", "other", "done", "", "", 100, 0},
		{"blocked", "a", "queued", "running-parent", "", 100, 0},
		{"ready", "a", "queued", "finished-parent", "", 100, 0},
		{"plain", "a", "queued", "", "", 100, 0},
		{"delivered", "a", "delivered", "", "", 100, 0},
		{"held", "a", "held", "", "", 100, 0},
		{"asking", "a", "held", "", "{}", 100, 0},
		{"updated", "a", "acked", "", "", 300, 200},
		{"active", "a", "acked", "", "", 100, 400},
		{"closed", "a", "done", "", "", 100, 0},
	}
	for _, f := range fixtures {
		_, err := db.Exec(`INSERT INTO messages(id,from_agent,to_agent,type,body,thread_id,status,after,asking,created_at,updated_at,active_at) VALUES(?,'sender',?,'task','',?,?,?,?,0,?,?)`, f.id, f.to, f.id, f.status, f.after, f.asking, f.updated, f.active)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := NewMessageRepo(db)
	ctx := t.Context()
	counts, err := r.OpenCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	acts, err := r.AckedActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []domain.AgentName{"a", "other", "missing"} {
		got, activity, err := r.OpenStateFor(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(counts[name]) {
			t.Fatalf("%s: counters differ: %v vs %v", name, got, counts[name])
		}
		for status, n := range counts[name] {
			if got[status] != n {
				t.Fatalf("%s %s: %d vs %d", name, status, got[status], n)
			}
		}
		if !reflect.DeepEqual(activity, acts[name]) {
			t.Fatalf("%s: activity differs: %v vs %v", name, activity, acts[name])
		}
	}
}
