package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

func TestRosterGroupsSharedAccountsIntoPools(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	inv, err := admin.InviteMember(c, api.InviteRequest{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.client("").Pair(c, inv.Link[strings.Index(inv.Link, "/c/")+3:], "bob-mac")
	if err != nil {
		t.Fatal(err)
	}
	bob := h.client(p.Token)
	enr, err := bob.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "bob-", MaxUses: 4}, false)
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, name := range []string{"bob-a", "bob-b", "bob-c", "bob-quiet"} {
		out, err := h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: name, Binding: api.Binding{Harness: "codex", SessionID: name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = out.Token
	}
	outsider := h.register(api.RegisterRequest{Name: "outsider", Binding: api.Binding{Harness: "codex", SessionID: "o"}})
	shared, ownHash := "qa_"+strings.Repeat("1", 64), "qa_"+strings.Repeat("2", 64)
	now := time.Now().UTC()
	report := func(token, hash string, used float64, at time.Time) {
		t.Helper()
		q := &api.Quota{Source: "codex", Provider: "codex", Plan: "chatgpt_subscription", Status: "ok", At: at, CheckedAt: at, Windows: []api.QuotaWindow{{Name: "primary", Used: used, DurationSec: 18000}}}
		if err := h.client(token).ReportRuntime(c, api.Runtime{CLI: "codex", Model: "gpt-5", Effort: "high", AccountIDHash: hash, Quota: q}); err != nil {
			t.Fatal(err)
		}
	}
	report(tokens["bob-a"], shared, .30, now.Add(-time.Minute))
	report(tokens["bob-b"], shared, .60, now) // the newer reading counts for the pool
	report(tokens["bob-c"], ownHash, .10, now)
	report(outsider, shared, .99, now)
	// Read two hours ago: too old to count, but its age is told.
	report(tokens["bob-quiet"], "qa_"+strings.Repeat("3", 64), .10, now.Add(-2*time.Hour))

	pr, err := bob.CreateProject(c, api.CreateProjectRequest{Name: "team"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bob-a", "bob-b", "bob-c", "bob-quiet"} {
		req := api.ProjectMemberRequest{Note: ptr("reviews " + name)}
		if name == "bob-a" {
			req.Role = ptr("coordinator")
		}
		if _, err := bob.PutProjectMember(c, pr.Name, name, req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := admin.PutProjectMember(c, pr.Name, "outsider", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}

	for _, who := range []string{"member", "coordinator agent"} {
		cl := bob
		if who != "member" {
			cl = h.client(tokens["bob-a"])
		}
		r, err := cl.Roster(c, "team")
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		by := map[string]api.RosterMember{}
		for _, m := range r.Members {
			by[m.Name] = m
		}
		if len(r.Members) != 5 || r.Members[0].Name != "bob-a" || by["bob-a"].Role != "coordinator" || by["bob-b"].Note != "reviews bob-b" {
			t.Fatalf("%s: members %+v", who, r.Members)
		}
		a, b, own, quiet, out := by["bob-a"], by["bob-b"], by["bob-c"], by["bob-quiet"], by["outsider"]
		if a.CLI != "codex" || a.Model != "gpt-5" || a.Effort != "high" || a.Kind != "agent" {
			t.Fatalf("%s: runtime %+v", who, a)
		}
		if a.Quota.Pool == "" || a.Quota.Pool != b.Quota.Pool || own.Quota.Pool != "" || !strings.HasPrefix(a.Quota.Pool, "pool_") {
			raw, _ := json.MarshalIndent(r, "", " ")
			t.Fatalf("%s: pools a=%q b=%q c=%q\n%s", who, a.Quota.Pool, b.Quota.Pool, own.Quota.Pool, raw)
		}
		if len(r.Pools) != 1 || len(r.Pools[0].Members) != 2 || r.Pools[0].Remaining == nil || *r.Pools[0].Remaining < .39 || *r.Pools[0].Remaining > .41 {
			t.Fatalf("%s: pool %+v", who, r.Pools)
		}
		if own.Quota.Availability != "available" || own.Quota.Remaining == nil || *own.Quota.Remaining < .89 {
			t.Fatalf("%s: own account %+v", who, own.Quota)
		}
		if quiet.Quota.Availability != "unknown" || quiet.Quota.AgeSeconds == nil || *quiet.Quota.AgeSeconds < 7000 || quiet.Quota.Remaining != nil {
			t.Fatalf("%s: old quota must be unknown with its age: %+v", who, quiet.Quota)
		}
		// Another owner's paid account: hidden, and in no pool of ours.
		if out.Quota.Visible || out.Quota.Availability != "unknown" || out.Quota.Pool != "" || out.Quota.Windows != nil {
			t.Fatalf("%s: outsider quota leaked: %+v", who, out.Quota)
		}
		raw, _ := json.Marshal(r)
		if strings.Contains(string(raw), shared) || strings.Contains(string(raw), ownHash) || strings.Contains(string(raw), "account_id_hash") {
			t.Fatalf("%s: account identity leaked: %s", who, raw)
		}
	}
	// Without a project: every agent the caller can see.
	r, err := bob.Roster(c, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Project != "" || len(r.Members) < 4 {
		t.Fatalf("roster without project: %+v", r.Members)
	}
}
