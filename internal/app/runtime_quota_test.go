package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestRuntimeMetadataPreservesQuotaUntilIdentityChanges(t *testing.T) {
	for _, change := range []string{"email", "stable-id", "echoed-old-quota", "fresh-new-quota", "legacy-cloud-cli"} {
		t.Run(change, func(t *testing.T) {
			c := context.Background()
			db, err := sqlite.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			repo := sqlite.NewAgentRepo(db)
			clock := &fakeClock{t: time.Now().UTC()}
			agent := &domain.Agent{ID: "a_demo", Name: "worker", Owner: "owner", TokenHash: "fixture", Binding: domain.Binding{Harness: "claude-cloud"}, CreatedAt: clock.t}
			if err := repo.Create(c, agent); err != nil {
				t.Fatal(err)
			}
			svc := app.NewMachineService(sqlite.NewMachineRepo(db), repo, nil, security.IDs{}, clock, time.Minute)
			rt := domain.Runtime{CLI: "claude-cloud", Account: "first@example.com", AccountIDHash: "qa_" + strings.Repeat("a", 64), Quota: &domain.Quota{Source: "claude", At: clock.t, CheckedAt: clock.t, Windows: []domain.QuotaWindow{{Name: "five_hour", Used: .42}}}}
			if change == "legacy-cloud-cli" {
				rt.CLI = "inbox"
			}
			put := func(rt domain.Runtime) domain.Runtime {
				t.Helper()
				if err := svc.SetRuntime(c, agent, rt); err != nil {
					t.Fatal(err)
				}
				got, err := repo.Get(c, agent.Name)
				if err != nil {
					t.Fatal(err)
				}
				return got.Runtime
			}
			original := put(rt)
			// An old reporter has no identity fields; omission is not an account switch.
			got := put(domain.Runtime{CLI: "claude-cloud", Model: "new-model"})
			if got.Quota == nil || got.Account != rt.Account || got.AccountIDHash != rt.AccountIDHash {
				t.Fatal("metadata erased private identity or quota")
			}
			// Case/space normalization must not invalidate the observation.
			got = put(domain.Runtime{CLI: "claude-cloud", Account: " FIRST@EXAMPLE.COM "})
			if got.Quota == nil {
				t.Fatal("equivalent identity invalidated quota")
			}
			updated := domain.Runtime{CLI: rt.CLI, Account: "second@example.com"}
			if change == "stable-id" {
				updated.Account = rt.Account
				updated.AccountIDHash = "qa_" + strings.Repeat("b", 64)
			}
			if change == "echoed-old-quota" {
				updated.Quota = original.Quota
			}
			if change == "fresh-new-quota" {
				q := *rt.Quota
				q.At = q.At.Add(time.Second)
				q.CheckedAt = q.At
				updated.Quota = &q
			}
			got = put(updated)
			if change == "fresh-new-quota" {
				if got.Quota == nil || !got.Quota.At.Equal(updated.Quota.At) {
					t.Fatal("new account observation lost")
				}
			} else if got.Quota != nil {
				t.Fatal("identity change retained old quota")
			}
			if change != "stable-id" && got.AccountIDHash != "" {
				t.Fatal("new email inherited old stable identity")
			}
		})
	}
}
