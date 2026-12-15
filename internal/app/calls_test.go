package app_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type callRig struct {
	s     *app.CallService
	r     *sqlite.CallRepo
	a     *sqlite.AgentRepo
	m     *sqlite.MessageRepo
	clock *stepClock
	agent *domain.Agent
	ctx   context.Context
}

func newCalls(t *testing.T) *callRig {
	t.Helper()
	db, e := sqlite.Open(filepath.Join(t.TempDir(), "calls.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	clock := &stepClock{now: now}
	if e = sqlite.NewMemberRepo(db).Create(ctx, &domain.Member{ID: "owner", Name: "owner", Role: domain.RoleOwner, CreatedAt: now}); e != nil {
		t.Fatal(e)
	}
	a := sqlite.NewAgentRepo(db)
	m := sqlite.NewMessageRepo(db)
	r := sqlite.NewCallRepo(db)
	agent := &domain.Agent{ID: "a1", Name: "worker", Owner: "owner", CreatedAt: now, TokenHash: "fixture"}
	if e = a.Create(ctx, agent); e != nil {
		t.Fatal(e)
	}
	return &callRig{app.NewCallService(r, a, m, security.IDs{}, clock, app.NewEventBus()), r, a, m, clock, agent, ctx}
}
func (r *callRig) task(t *testing.T, id, asking string) {
	t.Helper()
	e := r.m.Create(r.ctx, &domain.Message{ID: id, ThreadID: id, Type: domain.TypeTask, From: "@console:owner", To: r.agent.Name, Status: domain.StatusAcked, Asking: asking, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()})
	if e != nil {
		t.Fatal(e)
	}
}
func (r *callRig) policy(t *testing.T, grant bool, urgent bool, bypass bool) {
	t.Helper()
	p := domain.DefaultCallPolicy()
	old, _ := r.s.Policy(r.ctx, "owner", nil)
	p.Version = old.Version
	p.Enabled = true
	p.Zone = "UTC"
	if grant {
		p.Grants = append(p.Grants, domain.CallGrant{Agent: "worker", Event: "question", Urgent: urgent, BypassQuiet: bypass})
	}
	if _, e := r.s.Policy(r.ctx, "owner", &p); e != nil {
		t.Fatal(e)
	}
	if _, e := r.s.Presence(r.ctx, "owner", "desktop", true); e != nil {
		t.Fatal(e)
	}
}
func (r *callRig) request(t *testing.T, id string) *domain.Call {
	t.Helper()
	c, e := r.s.Request(r.ctx, r.agent, api.CallRequest{TaskID: id, Reason: "Please review the pending decision", Urgency: "urgent"}, false)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func (r *callRig) action(t *testing.T, id, action string) *domain.Call {
	t.Helper()
	c, e := r.s.Action(r.ctx, "owner", "desktop", id, api.CallAction{Action: action})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestCallsConsentOwnershipAndPhone(t *testing.T) {
	r := newCalls(t)
	r.task(t, "task1", "q1")
	c := r.request(t, "task1")
	if c.State != "failed" || c.Detail != "disabled" {
		t.Fatalf("default: %+v", c)
	}
	c, e := r.s.Request(r.ctx, r.agent, api.CallRequest{TaskID: "task1", Reason: "Test", Channel: "phone"}, true)
	if e != nil {
		t.Fatal(e)
	}
	if c.ID == "" {
		t.Fatal("missing call ID")
	}
	// A separate task avoids intentional event deduplication.
	r.task(t, "phone", "q2")
	c, e = r.s.Request(r.ctx, r.agent, api.CallRequest{TaskID: "phone", Reason: "Test", Channel: "phone"}, false)
	if e != nil || c.Detail != "channel_not_configured" {
		t.Fatalf("phone: %+v %v", c, e)
	}
	r.policy(t, false, false, false)
	r.task(t, "approval", "q3")
	c = r.request(t, "approval")
	if c.NeedsApproval || c.Urgency != "normal" {
		t.Fatalf("agent elevated priority: %+v", c)
	}
	if _, e = r.s.Action(r.ctx, "other-owner", "desktop", c.ID, api.CallAction{Action: "approve"}); !domain.IsCode(e, domain.CodeNotFound) {
		t.Fatalf("cross-owner: %v", e)
	}
	// Enabling calls once is durable consent; there is no per-call approval.
	if c = r.action(t, c.ID, "ring"); c.State != "ringing" {
		t.Fatal(c.State)
	}
	r.action(t, c.ID, "reject")
	r.clock.now = r.clock.now.Add(31 * time.Minute)
	if again := r.request(t, "approval"); again.ID != c.ID || again.State != "rejected" {
		t.Fatal("rejected event redialed")
	}
	if _, e = r.s.Request(r.ctx, &domain.Agent{ID: "other", Name: "stranger", Owner: "owner"}, api.CallRequest{TaskID: "approval", Reason: "Test"}, false); !domain.IsCode(e, domain.CodePermissionDenied) {
		t.Fatalf("foreign task: %v", e)
	}
}
func TestCallsAtomicClaimsQuotaAndRestart(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, false, false)
	r.task(t, "t1", "q1")
	c := r.request(t, "t1")
	if c.NeedsApproval || c.Urgency != "normal" {
		t.Fatal("wrong grant or urgency")
	}
	if _, e := r.s.Presence(r.ctx, "owner", "second", true); e != nil {
		t.Fatal(e)
	}
	s2 := app.NewCallService(r.r, r.a, r.m, security.IDs{}, r.clock, app.NewEventBus())
	var wg sync.WaitGroup
	states := make(chan string, 2)
	for i, s := range []*app.CallService{r.s, s2} {
		wg.Add(1)
		go func(i int, s *app.CallService) {
			defer wg.Done()
			device := []string{"desktop", "second"}[i]
			c, e := s.Action(r.ctx, "owner", device, c.ID, api.CallAction{Action: "ring"})
			if e == nil && c.State == "ringing" {
				if _, e = s.Connected(r.ctx, "owner", device, c.ID); e == nil {
					states <- "unexpected"
				}
				states <- device
			}
		}(i, s)
	}
	wg.Wait()
	close(states)
	winners := []string{}
	for s := range states {
		winners = append(winners, s)
	}
	if len(winners) != 1 {
		t.Fatalf("claims: %v", winners)
	}
	winner := winners[0]
	accepted, e := s2.Action(r.ctx, "owner", winner, c.ID, api.CallAction{Action: "accept"})
	if e != nil || accepted.State != "connected" {
		t.Fatalf("restart lost claim: %+v %v", accepted, e)
	}
	if accepted.ExpiresAt.Sub(accepted.ConnectedAt) != time.Hour {
		t.Fatal("connected call retained the ringing deadline")
	}
	if _, e = s2.Action(r.ctx, "owner", winner, c.ID, api.CallAction{Action: "accept"}); e != nil {
		t.Fatal("accept is not idempotent", e)
	}
	if _, e = s2.Action(r.ctx, "owner", winner, c.ID, api.CallAction{Action: "end"}); e != nil {
		t.Fatal(e)
	}
	for i := 2; i <= 4; i++ {
		id := fmt.Sprint("t", i)
		r.task(t, id, fmt.Sprint("q", i))
		c = r.request(t, id)
		c = r.action(t, c.ID, "ring")
		if i < 4 {
			if c.State != "ringing" {
				t.Fatal(c)
			}
			r.action(t, c.ID, "reject")
		} else if c.State != "failed" || c.Detail != "daily_limit" {
			t.Fatalf("quota: %+v", c)
		}
	}
}
func TestCallsQuestionCancellationQuietHoursAndRevocation(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, true, true)
	r.task(t, "task", "q1")
	c := r.request(t, "task")
	r.action(t, c.ID, "ring")
	r.action(t, c.ID, "accept")
	if _, e := r.m.Mutate(r.ctx, "task", func(m *domain.Message) ([]*domain.Message, error) { m.Asking = ""; return nil, nil }); e != nil {
		t.Fatal(e)
	}
	r.s.Sweep(r.ctx)
	if _, e := r.s.Connected(r.ctx, "owner", "desktop", c.ID); !domain.IsCode(e, domain.CodeInvalidState) {
		t.Fatal("answered question still callable", e)
	}
	r.clock.now = time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	r.policy(t, true, true, true)
	r.task(t, "urgent", "q2")
	c = r.request(t, "urgent")
	if c = r.action(t, c.ID, "ring"); c.State != "ringing" {
		t.Fatalf("explicit bypass failed: %+v", c)
	}
	r.action(t, c.ID, "reject")
	r.policy(t, true, false, false)
	r.task(t, "normal", "q3")
	c = r.request(t, "normal")
	if c = r.action(t, c.ID, "ring"); c.Detail != "quiet_hours" {
		t.Fatalf("quiet: %+v", c)
	}
	r.clock.now = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	r.policy(t, true, false, false)
	r.task(t, "revoke", "q4")
	c = r.request(t, "revoke")
	r.action(t, c.ID, "ring")
	p, _ := r.s.Policy(r.ctx, "owner", nil)
	p.Enabled = false
	if _, e := r.s.Policy(r.ctx, "owner", p); e != nil {
		t.Fatal(e)
	}
	list, e := r.s.List(r.ctx, "owner")
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range list.Calls {
		if x.ID == c.ID && x.State != "cancelled" {
			t.Fatalf("revocation: %+v", x)
		}
	}
}
func TestCallsExpiryDryRunAndOwnerChange(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, false, false)
	r.task(t, "task", "q1")
	if _, e := r.s.Request(r.ctx, r.agent, api.CallRequest{TaskID: "task", Reason: "Test"}, true); e != nil {
		t.Fatal(e)
	}
	v, _ := r.r.Get(r.ctx, "owner")
	if len(v.Calls) != 0 {
		t.Fatal("dry run wrote a call")
	}
	c := r.request(t, "task")
	r.clock.now = r.clock.now.Add(11 * time.Minute)
	r.s.Sweep(r.ctx)
	list, _ := r.s.List(r.ctx, "owner")
	if list.Calls[0].State != "timed_out" {
		t.Fatal(list)
	}
	r.policy(t, true, false, false)
	r.task(t, "owner-change", "q2")
	c = r.request(t, "owner-change")
	r.agent.Owner = ""
	if e := r.a.Save(r.ctx, r.agent); e != nil {
		t.Fatal(e)
	}
	r.s.Sweep(r.ctx)
	list, _ = r.s.List(r.ctx, "owner")
	for _, x := range list.Calls {
		if x.ID == c.ID && x.State != "cancelled" {
			t.Fatalf("owner change: %+v", x)
		}
	}
}

func TestCallsPolicyStaleDraftCannotRestoreRevokedConsent(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, false, false)
	old, e := r.s.Policy(r.ctx, "owner", nil)
	if e != nil {
		t.Fatal(e)
	}
	next := *old
	next.Enabled = false
	if _, e = r.s.Policy(r.ctx, "owner", &next); e != nil {
		t.Fatal(e)
	}
	if _, e = r.s.Policy(r.ctx, "owner", old); !domain.IsCode(e, domain.CodeConflict) {
		t.Fatal("stale policy restored consent", e)
	}
}

func TestCallsOwnerDailyLimitPreservesHistoryAcrossRestart(t *testing.T) {
	r := newCalls(t)
	r.policy(t, false, false, false)
	p, err := r.s.Policy(r.ctx, "owner", nil)
	if err != nil || p.DailyLimit != 3 {
		t.Fatalf("old policy default: %+v %v", p, err)
	}
	p.DailyLimit = 10
	if _, err := r.s.Policy(r.ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	// A restarted service must enforce the persisted setting on both desktop
	// and push claims, which share the same Action quota check.
	r.s = app.NewCallService(r.r, r.a, r.m, security.IDs{}, r.clock, app.NewEventBus())
	for i := 1; i <= 11; i++ {
		id := fmt.Sprintf("quota-%d", i)
		r.task(t, id, id)
		c := r.action(t, r.request(t, id).ID, "ring")
		if i <= 10 {
			if c.State != "ringing" {
				t.Fatalf("call %d blocked before configured limit: %+v", i, c)
			}
			r.action(t, c.ID, "reject")
		} else if c.State != "failed" || c.Detail != "daily_limit" {
			t.Fatalf("eleventh call escaped quota: %+v", c)
		}
	}
	p, err = r.s.Policy(r.ctx, "owner", nil)
	if err != nil || p.UsedToday != 10 {
		t.Fatalf("used today: %+v %v", p, err)
	}
	p.DailyLimit = 2
	p.UsedToday = 99 // A client cannot change the count.
	saved, err := r.s.Policy(r.ctx, "owner", p)
	if err != nil || saved.UsedToday != 10 {
		t.Fatalf("used today after saving: %+v %v", saved, err)
	}
	if again, _ := r.s.Policy(r.ctx, "owner", nil); again.UsedToday != 10 {
		t.Fatalf("a client's count was stored: %+v", again)
	}
	r.clock.now = r.clock.now.Add(24 * time.Hour)
	if tomorrow, _ := r.s.Policy(r.ctx, "owner", nil); tomorrow.UsedToday != 0 {
		t.Fatalf("yesterday's calls counted today: %+v", tomorrow)
	}
	r.clock.now = r.clock.now.Add(-24 * time.Hour)
	r.task(t, "lowered", "lowered")
	c := r.action(t, r.request(t, "lowered").ID, "ring")
	if c.Detail != "daily_limit" {
		t.Fatal("lowering quota forgot consumed calls", c)
	}
	stored, err := r.r.Get(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	rings := 0
	for _, c := range stored.Calls {
		if !c.RangAt.IsZero() {
			rings++
		}
	}
	if rings != 10 {
		t.Fatalf("policy changes rewrote call history: %d", rings)
	}
}

func TestCallsDailyLimitLegacySaveValidationAndAudit(t *testing.T) {
	r := newCalls(t)
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audits := sqlite.NewAuditRepo(db)
	r.s.SetAudit(app.NewAuditService(audits, security.IDs{}, r.clock, nil))
	p, err := r.s.Policy(r.ctx, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	p.DailyLimit = 10
	updated, err := r.s.Policy(r.ctx, "owner", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Policy(r.ctx, "owner", p); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatal("stale quota edit accepted", err)
	}
	for _, n := range []int{-1, 101} {
		next := *updated
		next.DailyLimit = n
		if _, err := r.s.Policy(r.ctx, "owner", &next); !domain.IsCode(err, domain.CodeInvalidArgument) {
			t.Fatalf("invalid quota %d: %v", n, err)
		}
	}
	// Older clients know only consent/quiet-hour fields. Their saves must not
	// reset a quota configured by a newer client.
	next := *updated
	next.DailyLimit = 0
	next.QuietFrom = 1200
	updated, err = r.s.Policy(r.ctx, "owner", &next)
	if err != nil || updated.DailyLimit != 10 {
		t.Fatalf("legacy save reset quota: %+v %v", updated, err)
	}
	entries, err := audits.List(r.ctx, domain.AuditFilter{Target: "owner"})
	if err != nil || len(entries) != 2 {
		t.Fatalf("failed edits changed audit: %+v %v", entries, err)
	}
	if !strings.Contains(entries[1].Detail, "daily_limit_before=3 daily_limit_after=10") ||
		!strings.Contains(entries[0].Detail, "daily_limit_before=10 daily_limit_after=10") {
		t.Fatalf("audit missing old/new quotas: %+v %+v", entries[0], entries[1])
	}
}

func TestCallsCooldownFollowsRingingAndQuestionChanges(t *testing.T) {
	r := newCalls(t)
	r.task(t, "task", "q1")
	old := r.request(t, "task")
	r.policy(t, true, false, false)
	c := r.request(t, "task")
	if c.ID == old.ID || c.State != "requested" {
		t.Fatal("enabling delivery could not retry an unrung request", c)
	}
	// Approval/queue time does not shorten the 30-minute ringing cooldown.
	for i := 0; i < 54; i++ {
		r.clock.now = r.clock.now.Add(10 * time.Second)
		if _, e := r.s.Presence(r.ctx, "owner", "desktop", true); e != nil {
			t.Fatal(e)
		}
	}
	r.policy(t, true, false, false)
	c = r.action(t, c.ID, "ring")
	if c.State != "ringing" {
		t.Fatal("fixture lost desktop lease", c)
	}
	r.action(t, c.ID, "accept")
	r.action(t, c.ID, "end")
	r.clock.now = r.clock.now.Add(22 * time.Minute)
	r.policy(t, true, false, false)
	if _, e := r.m.Mutate(r.ctx, "task", func(m *domain.Message) ([]*domain.Message, error) { m.Asking = "q2"; return nil, nil }); e != nil {
		t.Fatal(e)
	}
	if again := r.request(t, "task"); again.ID != c.ID {
		t.Fatal("a new question bypassed task ringing cooldown")
	}
}

func TestCallsDurableConsentClearsLegacyApprovalAndKeepsUrgentRevocation(t *testing.T) {
	r := newCalls(t)
	r.policy(t, false, false, false)
	r.task(t, "legacy", "q")
	c := r.request(t, "legacy")
	store, err := r.r.Get(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	store.Calls[0].NeedsApproval = true
	if err := r.r.Save(r.ctx, "owner", store, store.Generation); err != nil {
		t.Fatal(err)
	}
	list, err := r.s.List(r.ctx, "owner")
	if err != nil || list.Calls[0].NeedsApproval {
		t.Fatal("legacy approval gate remains", err)
	}
	r.action(t, c.ID, "ring")
	r.action(t, c.ID, "reject")
	r.policy(t, true, true, false)
	r.task(t, "urgent-revoke", "q2")
	c = r.request(t, "urgent-revoke")
	r.action(t, c.ID, "ring")
	p, err := r.s.Policy(r.ctx, "owner", nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Grants = nil
	if _, err := r.s.Policy(r.ctx, "owner", p); err != nil {
		t.Fatal(err)
	}
	list, err = r.s.List(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range list.Calls {
		if call.ID == c.ID && (call.State != "cancelled" || call.Detail != "authorization_revoked") {
			t.Fatal("urgent grant revocation no longer applies", call)
		}
	}
}
