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
