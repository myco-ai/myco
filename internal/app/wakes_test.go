package app_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWakeBusyUsesActivityAndBoundsOneOffDeferral(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      domain.Status
		age, active time.Duration
		asking      bool
		want        string
	}{
		{"stale acked", domain.StatusAcked, 2 * time.Hour, 2 * time.Hour, false, domain.RunSent},
		{"recent activity on old task", domain.StatusAcked, 2 * time.Hour, time.Minute, false, domain.RunSkipped},
		{"active", domain.StatusAcked, time.Minute, time.Minute, false, domain.RunSkipped},
		{"held", domain.StatusHeld, time.Minute, time.Minute, false, domain.RunSent},
		{"asking", domain.StatusAcked, time.Minute, time.Minute, true, domain.RunSent},
		{"old queue recently updated", domain.StatusQueued, 2 * time.Hour, time.Minute, false, domain.RunSent},
		{"recent queue", domain.StatusQueued, time.Minute, time.Minute, false, domain.RunSkipped},
		{"delivered stale", domain.StatusDelivered, 2 * time.Hour, 2 * time.Hour, false, domain.RunSent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			clock := &fakeClock{t: time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)}
			db, err := sqlite.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			ar, mr, rr := sqlite.NewAgentRepo(db), sqlite.NewMessageRepo(db), sqlite.NewAutomationRepo(db)
			msgs := app.NewMessageService(ar, mr, notify.NewMemory(), security.IDs{}, clock, app.DefaultMessagePolicy())
			reg := app.NewAgentService(ar, security.Tokens{}, security.IDs{}, clock, time.Minute, nil)
			registered, err := reg.Register(ctx, app.RegisterInput{Name: "worker", Binding: domain.Binding{Harness: "inbox", SessionID: "worker"}, AllowFrom: []string{"worker"}})
			if err != nil {
				t.Fatal(err)
			}
			agent := registered.Agent
			autos := app.NewAutomationService(rr, msgs, mr, security.Tokens{}, security.IDs{}, clock, slog.New(slog.NewTextHandler(io.Discard, nil)))
			approval := app.NewSuperagentService(nil, nil, ar, nil, msgs, nil, security.IDs{}, clock)
			wakes := app.NewWakeService(autos, ar, sqlite.NewSettingRepo(db), nil, approval, nil, nil, app.NewEventBus())
			wakes.SetOverview(app.NewOverviewService(ar, mr, clock, time.Minute))
			old, err := domain.NewMessage("old", "worker", "worker", domain.TypeTask, "old task", "", "", "", clock.t.Add(-tc.age))
			if err != nil {
				t.Fatal(err)
			}
			old.Status = tc.status
			old.UpdatedAt = old.CreatedAt
			if tc.status == domain.StatusQueued {
				old.UpdatedAt = clock.t.Add(-tc.active)
			}
			if tc.asking {
				old.Asking = "question"
			}
			if err = mr.Create(ctx, old); err != nil {
				t.Fatal(err)
			}
			if err = mr.TouchActive(ctx, old.ID, clock.t.Add(-tc.active)); err != nil {
				t.Fatal(err)
			}
			added, err := wakes.Create(ctx, app.Actor{Agent: agent}, "", app.WakeInput{InSec: 60, Note: "follow up", Busy: app.WakeBusySkip}, false)
			if err != nil {
				t.Fatal(err)
			}
			id := added.Automation.Automation.ID
			// An earlier wake task must obey the same live/stale rule too.
			saved, _ := rr.Get(ctx, id)
			saved.LastTask = old.ID
			if err = rr.Save(ctx, saved); err != nil {
				t.Fatal(err)
			}
			clock.t = clock.t.Add(time.Minute)
			autos.RunDue(ctx)
			runs, err := rr.Runs(ctx, id, 50)
			if err != nil || len(runs) != 1 || runs[0].Outcome != tc.want {
				t.Fatalf("first: %+v %v", runs, err)
			}
			saved, _ = rr.Get(ctx, id)
			if tc.want == domain.RunSent {
				if saved.Enabled {
					t.Fatal("one-off still enabled")
				}
				return
			}
			if saved.SkippedCount != 1 || saved.LastSkipReason != "busy" || !saved.NextRunAt.Equal(clock.t.Add(time.Minute)) {
				t.Fatalf("deferral not persisted: %+v", saved)
			}
			// Remain genuinely active across restarts; original due time, not skip
			// count or last retry, bounds the delay. Reading through a fresh repo
			// proves the counter is persisted rather than inferred from run history.
			due := saved.StartsAt
			for _, elapsed := range []time.Duration{app.MaxWakeBusyDelay - time.Minute, app.MaxWakeBusyDelay} {
				clock.t = due.Add(elapsed)
				if _, err = mr.Mutate(ctx, old.ID, func(m *domain.Message) ([]*domain.Message, error) {
					m.Status = domain.StatusAcked
					m.ActiveAt = clock.t
					return nil, nil
				}); err != nil {
					t.Fatal(err)
				}
				if err = mr.TouchActive(ctx, old.ID, clock.t); err != nil {
					t.Fatal(err)
				}
				autos.RunDue(ctx)
				saved, err = sqlite.NewAutomationRepo(db).Get(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if elapsed < app.MaxWakeBusyDelay {
					if saved.SkippedCount != 2 || !saved.Enabled {
						t.Fatalf("early: %+v", saved)
					}
				} else {
					latest, _ := rr.Runs(ctx, id, 1)
					if saved.Enabled || len(latest) != 1 || latest[0].Outcome != domain.RunSent || saved.SkippedCount != 2 {
						t.Fatalf("after cap: %+v %+v", saved, latest)
					}
				}
			}
		})
	}
}

// Wakes kept before the busy policy was stored have only SkipIfBusy, which
// was then the default: they keep skipping; new ones say what they chose.
func TestWakeBusyOfOlderRecords(t *testing.T) {
	for _, tc := range []struct {
		w    domain.Automation
		want string
	}{
		{domain.Automation{SkipIfBusy: true}, app.WakeBusySkip},
		{domain.Automation{}, app.WakeBusyQueue},
		{domain.Automation{Inputs: map[string]string{"wake_busy": "steer"}}, app.WakeBusySteer},
		{domain.Automation{SkipIfBusy: true, Inputs: map[string]string{"wake_busy": "skip"}}, app.WakeBusySkip},
	} {
		if got := app.WakeBusy(&tc.w); got != tc.want {
			t.Fatalf("%+v: %q, want %q", tc.w, got, tc.want)
		}
	}
}
