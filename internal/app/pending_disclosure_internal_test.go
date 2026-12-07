package app

import (
	"context"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

type mutateCounter struct {
	domain.MessageRepository
	byID    map[string]*domain.Message
	mutated []string
}

func (r *mutateCounter) Mutate(_ context.Context, id string, fn domain.MutateFunc) (*domain.Message, error) {
	r.mutated = append(r.mutated, id)
	m := *r.byID[id]
	if _, err := fn(&m); err != nil {
		return nil, err
	}
	*r.byID[id] = m
	return &m, nil
}

// An inbox wait shows the same pending messages again and again until they
// are pulled; only the first showing records the disclosure.
func TestPendingDisclosureWritesOnlyNewDisclosures(t *testing.T) {
	now := time.Now()
	fresh := &domain.Message{ID: "msg_new", To: "bob", Type: domain.TypeTask, Status: domain.StatusQueued, CreatedAt: now}
	shown := &domain.Message{ID: "msg_old", To: "bob", Type: domain.TypeTask, Status: domain.StatusQueued, CreatedAt: now, EverDelivered: true}
	repo := &mutateCounter{byID: map[string]*domain.Message{"msg_new": fresh, "msg_old": shown}}
	cp := func(m *domain.Message) *domain.Message { c := *m; return &c }
	out, err := preparePendingDisclosure(context.Background(), repo, "bob", []*domain.Message{cp(fresh), cp(shown)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || !out[0].EverDelivered || !out[1].EverDelivered {
		t.Fatalf("pending: %+v", out)
	}
	if len(repo.mutated) != 1 || repo.mutated[0] != "msg_new" {
		t.Fatalf("written: %v, want only msg_new", repo.mutated)
	}
	if !repo.byID["msg_new"].EverDelivered {
		t.Fatal("the new disclosure was not recorded")
	}
	// The next wait writes nothing.
	repo.mutated = nil
	if _, err := preparePendingDisclosure(context.Background(), repo, "bob", []*domain.Message{cp(repo.byID["msg_new"]), cp(shown)}, now); err != nil {
		t.Fatal(err)
	}
	if len(repo.mutated) != 0 {
		t.Fatalf("written again: %v", repo.mutated)
	}
}
