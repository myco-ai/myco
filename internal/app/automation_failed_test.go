package app_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// A scheduled run that could not start is told to its owner; one started by
// hand is not (its outcome shows where it was started).
func TestAutomationThatCannotStartTellsItsOwner(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)}
	svc, agents, _ := automations(t, clock)
	if _, err := agents.Register(ctx, app.RegisterInput{Name: "pm"}); err != nil {
		t.Fatal(err)
	}
	bus := app.NewEventBus()
	var mu sync.Mutex
	var failed []domain.AutomationFailed
	bus.Subscribe(func(_ context.Context, e domain.Event) {
		if f, ok := e.(domain.AutomationFailed); ok {
			mu.Lock()
			failed = append(failed, f)
			mu.Unlock()
		}
	})
	svc.SetEvents(bus)
	alice := app.Caller{Name: "alice", MemberID: "mem_1"}
	s := func(v string) *string { return &v }
	out, err := svc.Create(ctx, alice, app.AutomationInput{Name: s("standup"), To: s("pm"), Body: s("notes"), Cron: s("0 9 * * 1-5"), TZ: s("UTC")})
	if err != nil {
		t.Fatal(err)
	}
	// Its agent is gone by the time it runs.
	if _, err := agents.Remove(ctx, "pm", false); err != nil {
		t.Fatal(err)
	}
	if r, err := svc.RunNow(ctx, alice, out.Automation.ID); err != nil || r.Outcome != domain.RunFailed {
		t.Fatalf("run by hand: %+v %v", r, err)
	}
	clock.t = time.Date(2026, 11, 16, 9, 0, 10, 0, time.UTC)
	svc.RunDue(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(failed) != 1 || failed[0].Owner != "mem_1" || failed[0].Name != "standup" || failed[0].Agent != "pm" || failed[0].Error == "" {
		t.Fatalf("owner told: %+v", failed)
	}
	ch := app.AutomationNotices{}.Notices(ctx, failed[0])
	if len(ch.Add) != 1 {
		t.Fatal("no notice")
	}
	n := ch.Add[0]
	if n.Recipient != "mem_1" || n.Kind != domain.NoticeRunFail || n.Target != "agent:pm" || n.Actor != "pm" || !strings.HasPrefix(n.Subject, "standup: ") || n.Key == "" {
		t.Fatalf("notice: %+v", n)
	}
	wf := app.AutomationNotices{}.Notices(ctx, domain.AutomationFailed{Owner: "mem_1", Automation: "a1", Run: "r1", Workflow: "wf_1", Error: "this hub cannot start workflows"})
	if wf.Add[0].Target != "workflow:wf_1" || wf.Add[0].Actor != "" || wf.Add[0].Subject != "this hub cannot start workflows" {
		t.Fatalf("workflow notice: %+v", wf.Add[0])
	}
}
