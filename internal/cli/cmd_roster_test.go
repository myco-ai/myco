package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

func TestPrintRosterSaysUnknownAndPools(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	age := func(d time.Duration) *int64 { v := int64(d / time.Second); return &v }
	left := func(v float64) *float64 { return &v }
	r := &api.Roster{GeneratedAt: now, Project: "team", Members: []api.RosterMember{
		{Name: "lead", Kind: "agent", Role: "coordinator", State: "idle", CLI: "claude", Model: "opus", Machine: "mac", Access: "workspace-write", MaxAccess: "full",
			Quota: api.RosterQuota{Availability: "available", Visible: true, AgeSeconds: age(5 * time.Minute), Remaining: left(.62), Pool: "pool_1"}},
		{Name: "helper", Kind: "agent", State: "working", Note: "reviews PRs", InProgress: 1, Queued: 2, OpenTasks: 3,
			Quota: api.RosterQuota{Availability: "available", Visible: true, Remaining: left(.62), Pool: "pool_1"}},
		{Name: "old", Kind: "agent", State: "offline", Quota: api.RosterQuota{Availability: "unknown", Visible: true, AgeSeconds: age(3 * time.Hour)}},
		{Name: "never", Kind: "agent", State: "idle", Quota: api.RosterQuota{Availability: "unknown", Visible: true}},
		{Name: "theirs", Kind: "agent", State: "idle", Quota: api.RosterQuota{Availability: "unknown"}},
		{Name: "alice", Kind: "human", State: "idle", Quota: api.RosterQuota{Availability: "not_applicable"}},
	}, Pools: []api.QuotaPool{{ID: "pool_1", Provider: "claude", Members: []string{"lead", "helper"}, Availability: "available", Remaining: left(.62)}}}
	var b strings.Builder
	printRoster(&b, r)
	out := b.String()
	for _, want := range []string{
		"lead · coordinator · idle", "runs:  claude · opus · on mac   access: workspace-write (max full)",
		"62% left (read 5m ago) · shared pool pool_1 with helper", "does:  reviews PRs",
		"load:  1 at work, 2 queued, 0 on hold, 0 stale (3 open)",
		"quota: unknown for 3h", "quota: unknown (never reported)", "quota: hidden (not your account)",
		"alice · human · idle", "pool_1 (claude): lead, helper — 62% left",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out[strings.Index(out, "alice"):], "quota:") {
		t.Errorf("a person has no quota line:\n%s", out)
	}
}

// A CLI that goes through a third party is marked where the CLI is, with the
// models there; used-up quota says when it comes back.
func TestPrintRosterMarksThirdPartyAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	back := now.Add(90 * time.Minute)
	r := &api.Roster{GeneratedAt: now, Members: []api.RosterMember{
		{Name: "wsl-a", Kind: "agent", State: "idle", CLI: "claude", Model: "opus", Machine: "wsl", Provider: "api.deepseek.com", ThirdParty: true,
			ProviderLabel: "claude → api.deepseek.com", Models: []string{"deepseek-chat"}, Quota: api.RosterQuota{Availability: "unknown", Visible: true}},
		{Name: "codex-1", Kind: "agent", State: "idle", CLI: "codex", Provider: "openai",
			Quota: api.RosterQuota{Availability: "blocked", Visible: true, RecoversAt: &back}},
	}}
	var b strings.Builder
	printRoster(&b, r)
	out := b.String()
	for _, want := range []string{"runs:  ⚠ claude → api.deepseek.com · opus · on wsl", "models: deepseek-chat (from api.deepseek.com, not claude's own)",
		"quota: used up, back in 1h (12-18 13:30 UTC)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "models:") != 1 {
		t.Fatalf("an official CLI was given a models line:\n%s", out)
	}
}
