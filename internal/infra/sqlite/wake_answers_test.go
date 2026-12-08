package sqlite

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// A wake's task shows in its owner's chat with what the agent said to it:
// its reply and progress are self-addressed too, with no automation of
// their own. Other self-addressed messages, and answers to another wake
// when only some are shown, stay out.
func TestWakeChatKeepsTheAgentsAnswers(t *testing.T) {
	db, err := OpenTimed(":memory:", Timing{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewMessageRepo(db)
	ctx := t.Context()
	t0 := time.Unix(1_800_000_000, 0)
	add := func(id string, typ domain.MessageType, replyTo, automation string, at int) {
		t.Helper()
		m, err := domain.NewMessage(id, "a", "a", typ, id, "th_"+id, replyTo, "", t0.Add(time.Duration(at)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		m.Automation = automation
		if err := r.Create(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	add("w1", domain.TypeTask, "", "wak_1", 1)
	add("p1", domain.TypeProgress, "w1", "", 2)
	add("r1", domain.TypeReply, "w1", "", 3)
	add("w2", domain.TypeTask, "", "wak_2", 4)
	add("r2", domain.TypeReply, "w2", "", 5)
	add("n", domain.TypeNote, "", "", 6)          // a note to itself, no wake
	add("x", domain.TypeReply, "n", "", 7)        // answers something else
	add("t", domain.TypeTask, "", "aut_other", 8) // another automation
	ids := func(ms []*domain.Message, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(r.ListWakes(ctx, "a", nil, 0, 20)); got != "r2,w2,r1,p1,w1" {
		t.Fatalf("all wakes: %s", got)
	}
	if got := ids(r.ListWakes(ctx, "a", []string{"wak_1"}, 0, 20)); got != "r1,p1,w1" {
		t.Fatalf("one wake: %s", got)
	}
	if got := ids(r.ListWakesSince(ctx, "a", nil, t0.Add(2500*time.Millisecond).UnixMilli(), 20)); got != "r1,w2,r2" {
		t.Fatalf("since: %s", got)
	}
	of, err := r.ListWakesOf(ctx, []domain.AgentName{"a"}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(of["a"], nil); got != "r2,w2,r1,p1,w1" {
		t.Fatalf("wakes of: %s", got)
	}
}
