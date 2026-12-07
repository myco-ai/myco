package sqlite

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// A listing resolves quotas from one QuotaBook per owner instead of point
// reads per agent; it must answer exactly as those reads do, including the
// misses (other owners, ambiguous emails, unknown profiles).
func TestQuotaBookMatchesPointReads(t *testing.T) {
	db, e := Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	repo := NewAgentRepo(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	agent := func(name, owner, machine string) *domain.Agent {
		a, e := domain.NewAgent("id-"+name, domain.AgentName(name), domain.AgentSpec{}, "token-"+name, now)
		if e != nil {
			t.Fatal(e)
		}
		a.Owner, a.MachineID, a.Binding.Harness = owner, machine, "claude-cloud"
		if e = repo.Create(ctx, a); e != nil {
			t.Fatal(e)
		}
		return a
	}
	quota := func(used float64, at time.Time) *domain.Quota {
		return &domain.Quota{Source: "claude", Provider: "claude", Plan: "claude_subscription", Status: "ok", At: at, CheckedAt: at, Windows: []domain.QuotaWindow{{Name: "five_hour", Used: used}}}
	}
	put := func(a *domain.Agent, rt domain.Runtime) {
		t.Helper()
		if e := repo.SetRuntime(ctx, a.Name, rt); e != nil {
			t.Fatal(e)
		}
		fresh, e := repo.Get(ctx, a.Name)
		if e != nil {
			t.Fatal(e)
		}
		*a = *fresh
	}
	ref := "qp_" + strings.Repeat("1", 64)
	email := agent("email", "alice", "mac")
	put(email, domain.Runtime{CLI: "claude-cloud", Account: "Demo@Example.com", Quota: quota(.4, now)})
	stable := agent("stable", "alice", "")
	put(stable, domain.Runtime{CLI: "claude-cloud", Account: "same@example.com", AccountIDHash: "qa_" + strings.Repeat("a", 64), Quota: quota(.6, now)})
	conflict := agent("conflict", "alice", "")
	put(conflict, domain.Runtime{CLI: "claude-cloud", Account: "same@example.com", AccountIDHash: "qa_" + strings.Repeat("b", 64), Quota: quota(.2, now.Add(time.Second))})
	profiled := agent("profiled", "alice", "mac")
	pq := quota(.5, now)
	pq.ProfileRef = ref
	put(profiled, domain.Runtime{CLI: "claude", Quota: pq})
	bob := agent("bob", "bob", "")
	put(bob, domain.Runtime{CLI: "claude-cloud", Account: "demo@example.com", Quota: quota(.9, now)})

	probes := []*domain.Agent{email, stable, conflict, profiled, bob,
		{Name: "reader", Owner: "alice", Binding: domain.Binding{Harness: "claude-cloud"}, Runtime: domain.Runtime{CLI: "claude-cloud", Account: "demo@example.com"}},
		{Name: "ambiguous", Owner: "alice", Binding: domain.Binding{Harness: "claude-cloud"}, Runtime: domain.Runtime{CLI: "claude-cloud", Account: "same@example.com"}},
		{Name: "nobody", Owner: "alice", Binding: domain.Binding{Harness: "claude-cloud"}, Runtime: domain.Runtime{CLI: "claude-cloud"}},
		{Name: "moved", Owner: "carol", Binding: domain.Binding{Harness: "claude-cloud"}, Runtime: domain.Runtime{CLI: "claude-cloud", Account: "demo@example.com"}},
	}
	same := func(what string, point *domain.Quota, err error, book *domain.Quota) {
		t.Helper()
		if err != nil {
			if !domain.IsCode(err, domain.CodeNotFound) {
				t.Fatalf("%s: %v", what, err)
			}
			point = nil
		}
		p, _ := json.Marshal(point)
		b, _ := json.Marshal(book)
		if string(p) != string(b) || point != nil && (point.ReportedBy != book.ReportedBy || !point.ReportedAt.Equal(book.ReportedAt)) {
			t.Fatalf("%s: point read %s, book %s", what, p, b)
		}
	}
	hits := 0
	for _, owner := range []string{"alice", "bob", "carol", ""} {
		book, e := repo.QuotaBook(ctx, owner)
		if e != nil {
			t.Fatal(e)
		}
		for _, a := range probes {
			q, e := repo.GetAccountQuota(ctx, owner, a)
			same(owner+"/"+string(a.Name)+" account", q, e, book.AccountQuota(a))
			if e == nil {
				hits++
			}
		}
		for _, k := range [][3]string{{"mac", "claude", ref}, {"pc", "claude", ref}, {"mac", "codex", ref}} {
			q, e := repo.GetQuota(ctx, owner, k[0], k[1], k[2])
			same(owner+" profile "+k[0]+"/"+k[1], q, e, book.Quota(k[0], k[1], k[2]))
			if e == nil {
				hits++
			}
		}
	}
	if hits < 5 {
		t.Fatalf("fixture resolves too little to compare (%d hits)", hits)
	}
}
