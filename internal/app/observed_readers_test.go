package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// The hub wraps its message repository to publish events. The wrapper must
// keep its optional reader, or single-agent views fall back to
// the slow paths in production while tests of the bare repository pass.
func TestObservedMessagesKeepRecipientStateReader(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ar, mr := sqlite.NewAgentRepo(db), sqlite.NewMessageRepo(db)
	bus := app.NewEventBus()
	created := 0
	bus.Subscribe(func(_ context.Context, e domain.Event) {
		if _, ok := e.(domain.MessageCreated); ok {
			created++
		}
	})
	wrapped := app.ObserveMessages(mr, bus)
	if _, ok := wrapped.(domain.RecipientStateReader); !ok {
		t.Fatal("ObserveMessages hides OpenStateFor")
	}
	// A repository without it does not appear to have it.
	if _, ok := app.ObserveMessages(legacyStateMessages{mr}, bus).(domain.RecipientStateReader); ok {
		t.Fatal("ObserveMessages claims a reader the repository lacks")
	}

	m := &domain.Message{ID: "msg_1", From: "alice", To: "bob", ThreadID: "msg_1", Type: domain.TypeTask, Body: "x",
		Status: domain.StatusQueued, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := wrapped.Create(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if created != 1 {
		t.Fatalf("events: %d, want 1", created)
	}
	counts, _, err := wrapped.(domain.RecipientStateReader).OpenStateFor(t.Context(), "bob")
	if err != nil || counts[domain.StatusQueued] != 1 {
		t.Fatalf("OpenStateFor through the wrapper: %v %v", counts, err)
	}
	// The overview over the hub's wrapped repository reads one agent's
	// state without the all-agent counters.
	clock := &fakeClock{t: time.Now()}
	reg := app.NewAgentService(ar, security.Tokens{}, security.IDs{}, clock, time.Minute, nil)
	if _, err := reg.Register(t.Context(), app.RegisterInput{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	st, err := app.NewOverviewService(ar, app.ObserveMessages(recipientOnlyMessages{mr}, bus), clock, time.Minute).State(t.Context(), "bob")
	if err != nil || st.Queued != 1 {
		t.Fatalf("state: %+v %v", st, err)
	}
}
