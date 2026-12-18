package app_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
)

type callResultObserver struct{ queued chan domain.AgentName }

func (o callResultObserver) Queued(a domain.AgentName) { o.queued <- a }
func (o callResultObserver) Pulled(domain.AgentName)   {}

func TestCallOutcomesWakeInboxAndRunner(t *testing.T) {
	r := newCalls(t)
	r.task(t, "task", "question")
	n := notify.NewMemory()
	wake, cancel := n.Subscribe("inbox:worker")
	defer cancel()
	messages := app.NewMessageService(r.a, r.m, n, security.IDs{}, r.clock, app.DefaultMessagePolicy())
	observer := callResultObserver{make(chan domain.AgentName, 1)}
	messages.SetObserver(observer)
	r.s.SetOutcomeDelivery(messages)
	c := r.request(t, "task")
	select {
	case <-wake:
	default:
		t.Fatal("call result did not wake the inbox long-poll")
	}
	select {
	case agent := <-observer.queued:
		if agent != r.agent.Name {
			t.Fatal("wrong runner", agent)
		}
	default:
		t.Fatal("call result did not notify runner delivery")
	}
	mail, err := messages.Pull(r.ctx, r.agent, 10, 0, domain.TypeNote)
	if err != nil || len(mail) != 1 || !strings.Contains(mail[0].Body, c.ID) {
		t.Fatalf("result was not available in the inbox: %+v %v", mail, err)
	}
}

func callResult(t *testing.T, r *callRig, call *domain.Call) *domain.Message {
	t.Helper()
	m, err := r.m.FindByIdempotencyKey(r.ctx, app.AdminSender, "call-result:"+call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != domain.TypeNote || m.Status != domain.StatusQueued || m.To != r.agent.Name || m.ReplyTo != call.TaskID || !strings.Contains(m.Result, `"kind":"call_result"`) {
		t.Fatalf("not an inbox result: %+v", m)
	}
	return m
}

func TestCallOutcomesStatusThreadAndTaskIsolation(t *testing.T) {
	r := newCalls(t)
	r.policy(t, false, false, false)
	err := r.m.Create(r.ctx, &domain.Message{ID: "original", ThreadID: "older-thread", Type: domain.TypeTask, From: "@console:owner", To: r.agent.Name, Status: domain.StatusAcked, Asking: "question", CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()})
	if err != nil {
		t.Fatal(err)
	}
	c := r.request(t, "original")
	r.task(t, "newer-task", "newer-question")
	if _, err = r.m.FindByIdempotencyKey(r.ctx, app.AdminSender, "call-result:"+c.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatal("active call produced a terminal result", err)
	}
	r.action(t, c.ID, "ring")
	r.clock.now = r.clock.now.Add(time.Second)
	connected := r.action(t, c.ID, "accept")
	status, err := r.s.Status(r.ctx, r.agent, c.ID)
	if err != nil || status.Outcome != "connected" || !status.ConnectedAt.Equal(connected.ConnectedAt) {
		t.Fatalf("connected: %+v %v", status, err)
	}
	r.clock.now = r.clock.now.Add(time.Second)
	r.action(t, c.ID, "end")
	status, err = r.s.Status(r.ctx, r.agent, c.ID)
	if err != nil || status.State != "ended" || status.Outcome != "connected" || !status.OutcomeAt.Equal(r.clock.Now()) {
		t.Fatalf("ended: %+v %v", status, err)
	}
	note := callResult(t, r, c)
	if note.ThreadID != "older-thread" || !strings.Contains(note.Body, "owner answered") || !strings.Contains(note.Body, "not approval") {
		t.Fatalf("wrong thread/meaning: %+v", note)
	}
	for _, id := range []string{"original", "newer-task"} {
		m, e := r.m.Get(r.ctx, id)
		if e != nil || m.Status != domain.StatusAcked || m.Asking == "" {
			t.Fatalf("result changed task/question: %+v %v", m, e)
		}
	}
	r.action(t, c.ID, "end")
	r.s.Sweep(r.ctx)
	msgs, err := r.m.ListThread(r.ctx, "older-thread")
	if err != nil || len(msgs) != 2 {
		t.Fatalf("duplicate result: %d %v", len(msgs), err)
	}
}

func TestCallOutcomesRejectedMissedQuietAndDryRun(t *testing.T) {
	for _, kind := range []string{"rejected", "missed", "quiet_hours", "failed", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			r := newCalls(t)
			r.task(t, "task", "question")
			if kind != "failed" {
				r.policy(t, false, false, false)
			}
			if kind == "quiet_hours" {
				r.clock.now = time.Date(2026, 12, 11, 23, 0, 0, 0, time.UTC)
			}
			preview, err := r.s.Request(r.ctx, r.agent, api.CallRequest{TaskID: "task", Reason: "Preview"}, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = r.m.FindByIdempotencyKey(r.ctx, app.AdminSender, "call-result:"+preview.ID); !domain.IsCode(err, domain.CodeNotFound) {
				t.Fatal("dry run queued a result", err)
			}
			c := r.request(t, "task")
			switch kind {
			case "rejected":
				r.action(t, c.ID, "ring")
				r.action(t, c.ID, "reject")
			case "missed":
				r.clock.now = r.clock.now.Add(11 * time.Minute)
			case "cancelled":
				r.action(t, c.ID, "cancel")
			}
			status, err := r.s.Status(r.ctx, r.agent, c.ID)
			if err != nil || status.Outcome != kind {
				t.Fatalf("status: %+v %v", status, err)
			}
			m := callResult(t, r, c)
			if !strings.Contains(m.Body, "Call result: "+kind) {
				t.Fatal(m.Body)
			}
			if kind == "quiet_hours" && (status.QuietUntil.IsZero() || !strings.Contains(m.Body, "08:00:00Z")) {
				t.Fatalf("missing quiet end: %+v %s", status, m.Body)
			}
		})
	}
}

type callOutcomeUnavailable struct{ domain.MessageRepository }

func (r callOutcomeUnavailable) Create(ctx context.Context, m *domain.Message) error {
	if strings.HasPrefix(m.IdempotencyKey, "call-result:") {
		return domain.Errf(domain.CodeInternal, "fixture transient failure")
	}
	return r.MessageRepository.Create(ctx, m)
}

func TestCallOutcomesRecoverAfterRestartAndConcurrentSweep(t *testing.T) {
	r := newCalls(t)
	r.task(t, "task", "question")
	r.s = app.NewCallService(r.r, r.a, callOutcomeUnavailable{r.m}, security.IDs{}, r.clock, app.NewEventBus())
	c := r.request(t, "task") // Disabled is a terminal failure; message creation fails.
	v, err := r.r.Get(r.ctx, "owner")
	if err != nil || len(v.Calls) != 1 || !v.Calls[0].OutcomePending {
		t.Fatalf("missing durable outbox: %+v %v", v, err)
	}
	r.s = app.NewCallService(r.r, r.a, r.m, security.IDs{}, r.clock, app.NewEventBus())
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.s.Sweep(r.ctx) }()
	}
	wg.Wait()
	note := callResult(t, r, c)
	// Emulate a crash after Create but before the pending marker was acknowledged.
	v, err = r.r.Get(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	v.Calls[0].OutcomePending = true
	if err = r.r.Save(r.ctx, "owner", v, v.Generation); err != nil {
		t.Fatal(err)
	}
	r.s.Sweep(r.ctx)
	if again := callResult(t, r, c); again.ID != note.ID {
		t.Fatal("recovery duplicated the inbox note")
	}
	msgs, err := r.m.ListThread(r.ctx, "task")
	if err != nil || len(msgs) != 2 {
		t.Fatalf("duplicates: %d %v", len(msgs), err)
	}
	v, err = r.r.Get(r.ctx, "owner")
	if err != nil || v.Calls[0].OutcomePending {
		t.Fatalf("outbox not acknowledged: %+v %v", v, err)
	}
}

func TestCallOutcomesDoNotReplayHistoryOrLeakToOtherIdentity(t *testing.T) {
	r := newCalls(t)
	r.task(t, "task", "question")
	// Terminal records from before the feature have no pending marker.
	v, err := r.r.Get(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	v.Calls = append(v.Calls, domain.Call{ID: "old", Owner: "owner", Agent: "worker", AgentID: r.agent.ID, TaskID: "task", State: "rejected", CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()})
	if err = r.r.Save(r.ctx, "owner", v, v.Generation); err != nil {
		t.Fatal(err)
	}
	r.s.Sweep(r.ctx)
	if _, err = r.m.FindByIdempotencyKey(r.ctx, app.AdminSender, "call-result:old"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatal("upgrade replayed history", err)
	}
	other := &domain.Agent{ID: "sibling", Name: "sibling", Owner: "owner", TokenHash: "sibling-fixture", CreatedAt: r.clock.Now()}
	if err = r.a.Create(r.ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err = r.s.Status(r.ctx, other, "old"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatal("sibling read another agent call", err)
	}
	if err = r.a.Delete(r.ctx, r.agent.Name); err != nil {
		t.Fatal(err)
	}
	replacement := *r.agent
	replacement.ID = "replacement"
	replacement.TokenHash = "new-fixture"
	if err = r.a.Create(r.ctx, &replacement); err != nil {
		t.Fatal(err)
	}
	if _, err = r.s.Status(r.ctx, &replacement, "old"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatal("reused name read old call", err)
	}
	if _, err = r.s.Status(r.ctx, r.agent, "old"); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal("stale identity read old call", err)
	}
	v, err = r.r.Get(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	v.Calls[0].OutcomePending = true
	if err = r.r.Save(r.ctx, "owner", v, v.Generation); err != nil {
		t.Fatal(err)
	}
	r.s.Sweep(r.ctx)
	if _, err = r.m.FindByIdempotencyKey(r.ctx, app.AdminSender, "call-result:old"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatal("result leaked to replacement", err)
	}
}
