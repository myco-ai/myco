package app_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type goalRig struct {
	ctx      context.Context
	db       *sql.DB
	clock    *fakeClock
	agents   *sqlite.AgentRepo
	repo     *sqlite.GoalRepo
	messages *app.MessageService
	mr       *sqlite.MessageRepo
	svc      *app.GoalService
}

func newGoalRig(t *testing.T) *goalRig {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &goalRig{ctx: context.Background(), db: db, clock: &fakeClock{t: time.Unix(1800000000, 0)}, agents: sqlite.NewAgentRepo(db), repo: sqlite.NewGoalRepo(db), mr: sqlite.NewMessageRepo(db)}
	for _, name := range []string{"creator", "worker", "other"} {
		a, err := domain.NewAgent("agt_"+name, domain.AgentName(name), domain.AgentSpec{}, "test-hash-"+name, r.clock.t)
		if err != nil {
			t.Fatal(err)
		}
		a.Owner = "owner-demo"
		if err := r.agents.Create(r.ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	r.messages = app.NewMessageService(r.agents, r.mr, notify.NewMemory(), security.IDs{}, r.clock, app.DefaultMessagePolicy())
	r.svc = app.NewGoalService(r.repo, r.agents, r.messages, nil, nil, nil, security.IDs{}, r.clock)
	return r
}
func (r *goalRig) goal(t *testing.T, agent string) *domain.Goal {
	t.Helper()
	g, err := r.svc.Create(r.ctx, app.Actor{Admin: true}, app.GoalCreate{Agent: agent, Objective: "Prepare the patch", DoneWhen: "Checks pass"}, false)
	if err != nil {
		t.Fatal(err)
	}
	return g
}
func (r *goalRig) message(t *testing.T, typ domain.MessageType, status domain.Status) *domain.Message {
	t.Helper()
	m := &domain.Message{ID: "msg_existing", From: "creator", To: "worker", ThreadID: "msg_existing", Type: typ, Status: status, Body: "private existing work", CreatedAt: r.clock.t, UpdatedAt: r.clock.t}
	if err := r.mr.Create(r.ctx, m); err != nil {
		t.Fatal(err)
	}
	return m
}
func (r *goalRig) tick(t *testing.T) {
	t.Helper()
	if err := r.svc.Tick(r.ctx); err != nil {
		t.Fatal(err)
	}
}
func (r *goalRig) read(t *testing.T, id string) *domain.GoalRecord {
	t.Helper()
	g, err := r.repo.Get(r.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGoalNotificationsAndHeldTasksDoNotOccupyAgent(t *testing.T) {
	for _, typ := range []domain.MessageType{domain.TypeNote, domain.TypeReply, domain.TypeProgress, domain.TypeSteer} {
		for _, status := range []domain.Status{domain.StatusDelivered, domain.StatusAcked} {
			t.Run(fmt.Sprint(typ, "/", status), func(t *testing.T) {
				r := newGoalRig(t)
				g := r.goal(t, "worker")
				r.message(t, typ, status)
				r.tick(t)
				if got := r.read(t, g.ID).Goal; got.Round != 1 || got.WaitingReason != "" {
					t.Fatal(got)
				}
			})
		}
	}
	t.Run("held task", func(t *testing.T) {
		r := newGoalRig(t)
		g := r.goal(t, "worker")
		r.message(t, domain.TypeTask, domain.StatusHeld)
		r.tick(t)
		if r.read(t, g.ID).Goal.Round != 1 {
			t.Fatal("held task blocked wake")
		}
	})
}
func TestGoalWaitingTracksBusyAndNotifiesOnlyOnce(t *testing.T) {
	r := newGoalRig(t)
	g := r.goal(t, "worker")
	m := r.message(t, domain.TypeTask, domain.StatusAcked)
	r.tick(t)
	got := r.read(t, g.ID).Goal
	if got.Round != 0 || got.WaitingReason != "agent busy: 1 open tasks" || got.WaitingSince == nil || !got.WaitingSince.Equal(r.clock.t) {
		t.Fatal(got)
	}
	// Reporting access alone must not disclose scheduling diagnostics.
	worker, _ := r.agents.Get(r.ctx, "worker")
	view, err := r.svc.Get(r.ctx, app.Actor{Agent: worker}, g.ID)
	if err != nil || view.Goal.WaitingReason != "" || view.Goal.WaitingSince != nil {
		t.Fatal(view, err)
	}
	list, err := r.svc.List(r.ctx, app.Actor{Agent: worker}, "worker", "", true)
	if err != nil || len(list) != 1 || list[0].WaitingReason != "" {
		t.Fatal(list, err)
	}
	r.clock.t = r.clock.t.Add(time.Duration(g.EverySec) * time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.svc.Tick(r.ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	r.clock.t = r.clock.t.Add(time.Duration(g.EverySec) * time.Second)
	r.tick(t)
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE type='note' AND body LIKE 'Goal % is waiting since %'`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if !r.read(t, g.ID).Goal.WaitingSince.Equal(*got.WaitingSince) {
		t.Fatal("unchanged reason reset its start")
	}
	if _, err := r.db.Exec(`UPDATE messages SET status='done' WHERE id=?`, m.ID); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if got := r.read(t, g.ID); got.Goal.Round != 1 || got.Goal.WaitingReason != "" || got.Goal.WaitingSince != nil || got.WaitingNotifiedAt != nil {
		t.Fatal(got)
	}
}
func TestGoalQueuedWorkGoesFirstAndPauseClearsWait(t *testing.T) {
	r := newGoalRig(t)
	g := r.goal(t, "worker")
	r.message(t, domain.TypeTask, domain.StatusQueued)
	r.tick(t)
	if got := r.read(t, g.ID).Goal; got.Round != 0 || got.WaitingReason != "ordinary tasks queued: 1" {
		t.Fatal(got)
	}
	if _, err := r.svc.Change(r.ctx, app.Actor{Admin: true}, g.ID, "pause", "", app.GoalUpdate{}, false); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	if got := r.read(t, g.ID).Goal; got.WaitingReason != "" || got.WaitingSince != nil {
		t.Fatal(got)
	}
}

type failingGoalAgents struct {
	domain.AgentRepository
	fail bool
}

func (a *failingGoalAgents) Get(ctx context.Context, name domain.AgentName) (*domain.Agent, error) {
	if a.fail && name == "other" {
		return nil, errors.New("private backend detail must not be persisted")
	}
	return a.AgentRepository.Get(ctx, name)
}
func TestGoalSchedulingErrorDoesNotStarveOtherGoals(t *testing.T) {
	r := newGoalRig(t)
	good := r.goal(t, "worker")
	bad := r.goal(t, "other") // newest first, the bad goal precedes the good one
	agents := &failingGoalAgents{AgentRepository: r.agents, fail: true}
	r.svc = app.NewGoalService(r.repo, agents, r.messages, nil, nil, nil, security.IDs{}, r.clock)
	if err := r.svc.Tick(r.ctx); err == nil || !strings.Contains(err.Error(), bad.ID) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	if got := r.read(t, bad.ID).Goal; got.WaitingReason != "scheduling error: internal" || got.WaitingSince == nil {
		t.Fatal(got)
	}
	if r.read(t, good.ID).Goal.Round != 1 {
		t.Fatal("bad goal starved good goal")
	}
	agents.fail = false
	r.tick(t)
	if got := r.read(t, bad.ID).Goal; got.Round != 1 || got.WaitingReason != "" || got.WaitingSince != nil {
		t.Fatal(got)
	}
}

func TestGoalWaitingReasonChangesAndExpiryRetainsCause(t *testing.T) {
	r := newGoalRig(t)
	g := r.goal(t, "worker")
	m := r.message(t, domain.TypeTask, domain.StatusQueued)
	r.tick(t)
	first := r.read(t, g.ID).Goal.WaitingSince
	r.clock.t = r.clock.t.Add(time.Minute)
	if _, err := r.db.Exec(`UPDATE messages SET status='delivered' WHERE id=?`, m.ID); err != nil {
		t.Fatal(err)
	}
	r.tick(t)
	got := r.read(t, g.ID).Goal
	if got.WaitingReason != "agent busy: 1 open tasks" || got.WaitingSince == nil || !got.WaitingSince.After(*first) {
		t.Fatal(got)
	}
	r.clock.t = g.Deadline
	r.tick(t)
	got = r.read(t, g.ID).Goal
	if got.State != "expired" || got.Round != 0 || got.WaitingReason != "agent busy: 1 open tasks" {
		t.Fatal(got)
	}
}
