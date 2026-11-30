package domain

import (
	"testing"
	"time"
)

func TestResolveQuotaKeepsLocalConnectionStatus(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(time.Hour)
	for _, status := range []string{"ok", "auth_required", "no_credentials", "transient_error"} {
		t.Run(status, func(t *testing.T) {
			a := &Agent{ID: "target", Runtime: Runtime{CLI: "claude", Account: "demo@example.com", Quota: &Quota{Provider: "claude", Plan: "claude_subscription", Status: status, At: now.Add(-time.Minute), Windows: []QuotaWindow{{Name: "five_hour", Used: .1}}}}}
			shared := &Quota{Provider: "claude", Plan: "claude_subscription", Status: "ok", At: now, ReportedBy: "donor", ReportedAt: now, Windows: []QuotaWindow{{Name: "five_hour", Used: .9, ResetsAt: &reset}}}
			got := ResolveQuotaNumbers(a, nil, shared, now)
			if got.Status != status || got.At != now || got.Windows[0].Used != .9 || !got.Shared {
				t.Fatalf("wrong shared state: %+v", got)
			}
			shared.At = now.Add(-2 * time.Hour)
			got = ResolveQuotaNumbers(a, nil, shared, now)
			if got.Windows[0].Used != .1 || got.Shared {
				t.Fatal("expired shared numbers won")
			}
			shared.At = now
			shared.Windows[0].ResetsAt = &shared.At
			got = ResolveQuotaNumbers(a, nil, shared, now)
			if got.Windows[0].Used != .1 {
				t.Fatal("reset shared window won")
			}
		})
	}
}
func TestSubscriptionQuotaContextDoesNotBorrowOAuthForAPI(t *testing.T) {
	for _, rt := range []Runtime{
		{CLI: "claude", Account: "a@example.com"},
		{CLI: "claude", Account: "a@example.com", ProviderHost: "gateway.example", Quota: &Quota{Provider: "claude", Plan: "claude_subscription"}},
		{CLI: "claude", Quota: &Quota{Provider: "glm", Plan: "coding_plan"}},
		{CLI: "claude", Quota: &Quota{Provider: "claude", Plan: "api"}},
		{CLI: "claude", Quota: &Quota{Provider: "claude", Plan: "claude_subscription", Status: "unsupported"}},
		{CLI: "claude", Quota: &Quota{Provider: "claude", SourceKind: "statusline"}},
	} {
		if p, _ := SubscriptionQuotaContext(&Agent{Runtime: rt}); p != "" {
			t.Fatal("unqualified/API context shared")
		}
	}
	if p, plan := SubscriptionQuotaContext(&Agent{Binding: Binding{Harness: "claude-cloud"}, Runtime: Runtime{Account: "a@example.com"}}); p != "claude" || plan != "claude_subscription" {
		t.Fatal("legacy cloud identity unavailable")
	}
}

func TestResolveQuotaPlaceholderCannotClearAuthenticationFailure(t *testing.T) {
	now := time.Now().UTC()
	shared := &Quota{Provider: "claude", Plan: "claude_subscription", Status: "ok", At: now, Windows: []QuotaWindow{{Name: "five_hour", Used: .6}}}
	for _, status := range []string{"auth_required", "no_credentials", "throttled"} {
		for _, code := range []string{"pending", "collector_busy"} {
			a := &Agent{Runtime: Runtime{Quota: &Quota{Provider: "claude", Plan: "claude_subscription", Status: status, ErrorCode: code}}}
			if got := ResolveQuotaNumbers(a, nil, shared, now); got.Status != status || got.Windows[0].Used != .6 {
				t.Fatalf("local state %s was cleared by %s", status, code)
			}
		}
	}
}

func TestSubscriptionQuotaCloudUnsupportedAPIIsNotShared(t *testing.T) {
	for _, q := range []*Quota{
		{Provider: "claude", Source: "claude", Plan: "api", Status: "unsupported"},
		{Provider: "unknown", Source: "claude", SourceKind: "official_api", Status: "unsupported"},
		{Provider: "kimi", Source: "kimi", Plan: "coding_plan", Status: "unsupported"},
	} {
		a := &Agent{Binding: Binding{Harness: "claude-cloud"}, Runtime: Runtime{Quota: q}}
		if p, _ := SubscriptionQuotaContext(a); p != "" {
			t.Fatal("cloud binding joined an API quota to a subscription")
		}
	}
}

func TestResolveQuotaExpiredAccountObservationDoesNotRegress(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(24 * time.Hour)
	for _, status := range []string{"ok", "unknown", "auth_required", "no_credentials", "transient_error"} {
		t.Run(status, func(t *testing.T) {
			oldAt, newAt := now.Add(-24*time.Hour), now.Add(-2*time.Hour)
			own := &Quota{Provider: "claude", Plan: "claude_subscription", Status: status, ErrorCode: "local", At: oldAt, Windows: []QuotaWindow{{Name: "seven_day", Used: .86, ResetsAt: &reset}}}
			a := &Agent{ID: "peer", Runtime: Runtime{Quota: own}}
			shared := &Quota{Provider: "claude", Plan: "claude_subscription", Status: "ok", At: newAt, ReportedBy: "reporter", ReportedAt: newAt.Add(time.Second), Windows: []QuotaWindow{{Name: "seven_day", Used: .91, ResetsAt: &reset}}}
			got := ResolveQuotaNumbers(a, nil, shared, now)
			expectedStatus := status
			if status == "ok" {
				expectedStatus = "unknown"
			}
			if got == nil || got.Status != expectedStatus || !got.At.Equal(newAt) || got.Windows[0].Used != .91 || !got.Shared || !got.SharedAt.Equal(shared.ReportedAt) {
				t.Fatal("expired newest reference regressed or was marked usable")
			}
			if !own.At.Equal(oldAt) || own.Windows[0].Used != .86 || !shared.At.Equal(newAt) {
				t.Fatal("stored observations were mutated")
			}
			for _, other := range []Quota{
				{Provider: "codex", Plan: "chatgpt_subscription", At: now.Add(-time.Hour * 2), Windows: shared.Windows},
				{Provider: "claude", Plan: "api", At: now.Add(-time.Hour * 2), Windows: shared.Windows},
				{Provider: "claude", Plan: "claude_subscription", At: now.Add(time.Hour), Windows: shared.Windows},
			} {
				if q := ResolveQuotaNumbers(a, nil, &other, now); !q.At.Equal(oldAt) {
					t.Fatal("ineligible reference entered the account view")
				}
			}
		})
	}
	// A peer with no old local observation can still show the latest expired
	// account sample as unknown; the one-hour freshness lease is not extended.
	shared := &Quota{Provider: "claude", Plan: "claude_subscription", At: now.Add(-2 * time.Hour), ReportedBy: "reporter", Windows: []QuotaWindow{{Name: "seven_day", Used: .91, ResetsAt: &reset}}}
	peer := &Agent{ID: "new-peer", Binding: Binding{Harness: "claude-cloud"}, Runtime: Runtime{Account: "demo@example.com"}}
	got := ResolveQuotaNumbers(peer, nil, shared, now)
	if got == nil || got.Status != "unknown" || !got.At.Equal(shared.At) || !got.Shared {
		t.Fatal("peer lost expired reference or recovered freshness")
	}
}
