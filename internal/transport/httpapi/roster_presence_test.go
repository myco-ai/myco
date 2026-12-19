package httpapi

import (
	"github.com/myco-ai/myco/internal/domain"
	"testing"
	"time"
)

func TestRosterAwayHonorsRestartLease(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, away string
		until      time.Time
		want       string
	}{
		{"live restart", "updating", now.Add(time.Minute), "updating"},
		{"lease upper boundary", "updating", now.Add(domain.RestartLease), "updating"},
		{"expired exactly", "updating", now, ""},
		{"machine disappeared hours ago", "updating", now.Add(-2 * time.Hour), ""},
		{"missing lease", "updating", time.Time{}, ""},
		{"unbounded lease", "updating", now.Add(domain.RestartLease + time.Second), ""},
		{"explicit stop", "stopped", time.Time{}, "stopped"},
		{"ordinary offline", "", time.Time{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := domain.Runtime{Away: tc.away, RestartingUntil: tc.until}
			if got := rosterAway(rt, now); got != tc.want {
				t.Fatalf("away=%q, want %q", got, tc.want)
			}
		})
	}
}
