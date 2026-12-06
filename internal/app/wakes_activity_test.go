package app

import (
	"github.com/myco-ai/myco/internal/domain"
	"testing"
	"time"
)

func TestWakeBusyMatchesOverviewActivityWindow(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	agent := &domain.Agent{Name: "worker"}
	for _, tc := range []struct {
		name             string
		window           time.Duration
		overview, runner bool
	}{
		{"runner", StaleRunner, true, true},
		{"session", StaleSession, true, false},
		{"fallback", 10 * time.Minute, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wakes := &WakeService{}
			if tc.overview {
				o := NewOverviewService(nil, nil, fixedClock{t: now}, time.Minute)
				p := NewPresence(fixedClock{t: now}, 30*time.Minute)
				if tc.runner {
					p.RunnerPulled(agent.Name)
				}
				o.SetPresence(p)
				wakes.SetOverview(o)
			}
			for _, recent := range []bool{false, true} {
				at := now.Add(-tc.window)
				if recent {
					at = at.Add(time.Millisecond)
				}
				m := &domain.Message{Type: domain.TypeTask, Status: domain.StatusAcked, CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour), ActiveAt: at}
				if got := wakes.busyTask(m, agent, now); got != recent {
					t.Fatalf("active %v: busy=%v", at, got)
				}
			}
		})
	}
}
