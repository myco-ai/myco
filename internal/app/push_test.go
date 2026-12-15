package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type pushSender struct {
	messages []domain.PushMessage
	result   domain.PushResult
}

func (s *pushSender) Send(_ context.Context, m domain.PushMessage) domain.PushResult {
	s.messages = append(s.messages, m)
	return s.result
}

type pushRig struct {
	s        *app.PushService
	calls    *app.CallService
	sender   *pushSender
	clock    *stepClock
	repo     *sqlite.PushRepo
	callRepo *sqlite.CallRepo
	messages *sqlite.MessageRepo
	agent    *domain.Agent
	ctx      context.Context
}

func newPush(t *testing.T) *pushRig {
	t.Helper()
	db, e := sqlite.Open(filepath.Join(t.TempDir(), "push.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	clock := &stepClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	if e = sqlite.NewMemberRepo(db).Create(ctx, &domain.Member{ID: "owner", Name: "owner", Role: domain.RoleOwner, CreatedAt: clock.Now()}); e != nil {
		t.Fatal(e)
	}
	if e = sqlite.NewConsoleTokenRepo(db).Create(ctx, &domain.ConsoleToken{ID: "phone", Name: "phone", MemberID: "owner", TokenHash: "fixture", CreatedAt: clock.Now()}); e != nil {
		t.Fatal(e)
	}
	agent := &domain.Agent{ID: "agent-id", Name: "worker", Owner: "owner", TokenHash: "agentfixture", CreatedAt: clock.Now()}
	agents := sqlite.NewAgentRepo(db)
	if e = agents.Create(ctx, agent); e != nil {
		t.Fatal(e)
	}
	repo := sqlite.NewPushRepo(db)
	messages := sqlite.NewMessageRepo(db)
	callRepo := sqlite.NewCallRepo(db)
	bus := app.NewEventBus()
	calls := app.NewCallService(callRepo, agents, messages, security.IDs{}, clock, bus)
	sender := &pushSender{result: domain.PushResult{Status: 200}}
	s := app.NewPushService(repo, sender, calls, security.IDs{}, clock, nil)
	calls.SetPushDevices(s.CallDevices)
	bus.Subscribe(s.Observe)
	if _, e = s.Register(ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC"}, Environment: "sandbox", AlertToken: "aabb", VoIPToken: "ccdd"}); e != nil {
		t.Fatal(e)
	}
	return &pushRig{s, calls, sender, clock, repo, callRepo, messages, agent, ctx}
}
func TestPushNoticePreferencesAndRevocation(t *testing.T) {
	r := newPush(t)
	n := &domain.Notice{ID: "notice", Seq: 1, Recipient: "owner", Target: "agent:worker", Actor: "worker", Announce: false, Subject: "private question"}
	r.s.Deliver(r.ctx, n)
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("muted notice queued")
	}
	n.Announce = true
	r.s.Deliver(r.ctx, n)
	r.s.Deliver(r.ctx, n)
	if !r.s.DeliverOne(r.ctx) || r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
		t.Fatal("notice duplicated")
	}
	m := r.sender.messages[0]
	if m.Kind != "alert" || strings.Contains(string(m.Payload), "private question") {
		t.Fatal("private content sent")
	}
	n.ID = "notice2"
	n.Seq = 2
	r.s.Deliver(r.ctx, n)
	if e := r.s.Revoke(r.ctx, "owner", "phone"); e != nil {
		t.Fatal(e)
	}
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 {
		t.Fatal("revoked device received queued push")
	}
}
func TestPushAlertRetryRechecksSettledAndRotation(t *testing.T) {
	r := newPush(t)
	r.sender.result = domain.PushResult{Status: 503, Reason: "ServiceUnavailable"}
	r.s.Deliver(r.ctx, &domain.Notice{ID: "n", Seq: 1, Recipient: "owner", Actor: "worker", Announce: true})
	r.s.DeliverOne(r.ctx)
	r.clock.now = r.clock.now.Add(6 * time.Second)
	r.s.SetNoticeCheck(func(context.Context, string, string, bool) bool { return false })
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 {
		t.Fatal("settled notice retried")
	}
	r.s.SetNoticeCheck(nil)
	r.s.Deliver(r.ctx, &domain.Notice{ID: "n2", Seq: 2, Recipient: "owner", Actor: "worker", Announce: true})
	if _, e := r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC"}, Environment: "sandbox", AlertToken: "eeff", VoIPToken: "ccdd"}); e != nil {
		t.Fatal(e)
	}
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 {
		t.Fatal("old registration intent delivered to new registration")
	}
}
func TestPushCallAlertRequiresConsentAndClaimsOnlyOneDevice(t *testing.T) {
	r := newPush(t)
	now := r.clock.Now()
	if e := r.messages.Create(r.ctx, &domain.Message{ID: "task", ThreadID: "task", Type: domain.TypeTask, From: "@console:owner", To: "worker", Status: domain.StatusAcked, Asking: "question", CreatedAt: now, UpdatedAt: now}); e != nil {
		t.Fatal(e)
	}
	p := domain.DefaultCallPolicy()
	p.Enabled = true
	p.Zone = "UTC"
	p.QuietFrom = 0
	p.QuietTo = 0
	if _, e := r.calls.Policy(r.ctx, "owner", &p); e != nil {
		t.Fatal(e)
	}
	c, e := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "task", Reason: "private call reason"}, false)
	if e != nil {
		t.Fatal(e)
	}
	if !c.NeedsApproval || c.State != "requested" || r.s.DeliverOne(r.ctx) {
		t.Fatal("unauthorized call pushed")
	}
	if _, e = r.calls.Action(r.ctx, "owner", "phone", c.ID, api.CallAction{Action: "approve"}); e != nil {
		t.Fatal(e)
	}
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
		t.Fatal("approved call not pushed")
	}
	m := r.sender.messages[0]
	if m.Kind != "call_alert" || strings.Contains(string(m.Payload), "private call reason") || !strings.Contains(string(m.Payload), "call_uuid") {
		t.Fatal("bad VoIP payload")
	}
	store, e := r.callRepo.Get(r.ctx, "owner")
	if e != nil {
		t.Fatal(e)
	}
	if store.Calls[0].Device != "phone" || store.Calls[0].State != "ringing" {
		t.Fatal("call not atomically claimed")
	}
	if _, e = r.calls.Action(r.ctx, "owner", "other", c.ID, api.CallAction{Action: "ring"}); !domain.IsCode(e, domain.CodeConflict) {
		t.Fatal("second device took call", e)
	}
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("VoIP was retried")
	}
}

func TestPushDevicePreferencesExpiryAndPendingMute(t *testing.T) {
	r := newPush(t)
	n := &domain.Notice{ID: "p1", Seq: 1, Recipient: "owner", Target: "agent:worker", Actor: "worker", Kind: domain.NoticeProgress, Announce: true, MessageID: "message-one"}
	r.s.Deliver(r.ctx, n)
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("progress_too=false ignored")
	}
	in := api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "aabb", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, ProgressToo: true, Zone: "UTC"}}
	if _, e := r.s.Register(r.ctx, "owner", "phone", in); e != nil {
		t.Fatal(e)
	}
	r.s.Deliver(r.ctx, n)
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 || !strings.Contains(string(r.sender.messages[0].Payload), `"message_id":"message-one"`) || !strings.Contains(string(r.sender.messages[0].Payload), `"workspace_id":"workspace-fixture"`) {
		t.Fatal("routing/dedup missing")
	}
	n.ID = "pending"
	n.Seq = 2
	r.s.Deliver(r.ctx, n)
	in.NotificationPrefs.MutedTargets = []string{"agent:worker"}
	if _, e := r.s.Register(r.ctx, "owner", "phone", in); e != nil {
		t.Fatal(e)
	}
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 {
		t.Fatal("new mute did not suppress pending alert")
	}
	in.NotificationPrefs.MutedTargets = nil
	in.NotificationPrefs.QuietHours = true
	in.NotificationPrefs.QuietFrom = 11 * 60
	in.NotificationPrefs.QuietTo = 13 * 60
	if _, e := r.s.Register(r.ctx, "owner", "phone", in); e != nil {
		t.Fatal(e)
	}
	if ds, e := r.s.CallDevices(r.ctx, "owner"); e != nil || len(ds) != 0 {
		t.Fatal("DND did not disable call delivery")
	}
	in.NotificationPrefs.QuietHours = false
	if _, e := r.s.Register(r.ctx, "owner", "phone", in); e != nil {
		t.Fatal(e)
	}
	r.clock.now = r.clock.now.Add(31 * 24 * time.Hour)
	if ds, e := r.s.CallDevices(r.ctx, "owner"); e != nil || len(ds) != 0 {
		t.Fatal("expired registration still receives calls")
	}
	n.ID = "expired"
	n.Seq = 3
	r.s.Deliver(r.ctx, n)
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("expired registration queued alert")
	}
}

func TestPushCallDailyLimitBeforeSending(t *testing.T) {
	r := newPush(t)
	p := domain.DefaultCallPolicy()
	p.Enabled = true
	p.Zone = "UTC"
	p.QuietFrom = 0
	p.QuietTo = 0
	p.Grants = []domain.CallGrant{{Agent: "worker", Event: "question"}}
	if _, e := r.calls.Policy(r.ctx, "owner", &p); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		id := fmt.Sprint("task", i)
		now := r.clock.Now()
		if e := r.messages.Create(r.ctx, &domain.Message{ID: id, ThreadID: id, Type: domain.TypeTask, From: "@console:owner", To: "worker", Status: domain.StatusAcked, Asking: id + "question", CreatedAt: now, UpdatedAt: now}); e != nil {
			t.Fatal(e)
		}
		c, e := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: id, Reason: "Please review"}, false)
		if e != nil {
			t.Fatal(e)
		}
		r.s.DeliverOne(r.ctx)
		if i < 3 {
			if _, e = r.calls.Action(r.ctx, "owner", "phone", c.ID, api.CallAction{Action: "reject"}); e != nil {
				t.Fatal(e)
			}
		}
	}
	if len(r.sender.messages) != 3 {
		t.Fatalf("daily call cap checked after push: got %d", len(r.sender.messages))
	}
}

func TestPushProjectReplyKeepsCanonicalAgentTarget(t *testing.T) {
	r := newPush(t)
	n := &domain.Notice{ID: "project-reply", Seq: 1, Recipient: "owner", Target: "agent:worker", Actor: "worker", Project: "team", Kind: domain.NoticeAnswered, MessageID: "reply-message", Subject: "private reply content", Announce: true}
	r.s.Deliver(r.ctx, n)
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
		t.Fatal("project member reply was not delivered")
	}
	var payload map[string]any
	if err := json.Unmarshal(r.sender.messages[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["target"] != n.Target || payload["page"] != n.Target {
		t.Fatalf("project membership changed canonical navigation: target=%v page=%v", payload["target"], payload["page"])
	}
	if payload["actor"] != n.Actor || payload["project"] != n.Project || payload["message_id"] != n.MessageID {
		t.Fatal("routing/mute/deduplication metadata missing")
	}
	if strings.Contains(string(r.sender.messages[0].Payload), n.Subject) {
		t.Fatal("private content in project reply push")
	}
}

func TestPushProjectNoticeMutesBeforeQueueAndBeforeSend(t *testing.T) {
	for _, target := range []string{"agent:worker", "project:team"} {
		for _, mute := range []string{"agent:worker", "project:team"} {
			for _, phase := range []string{"before_queue", "while_queued", "before_retry"} {
				t.Run(target+"/"+mute+"/"+phase, func(t *testing.T) {
					r := newPush(t)
					n := &domain.Notice{ID: "project-notice", Seq: 1, Recipient: "owner", Target: target, Actor: "worker", Project: "team", Kind: domain.NoticeAnswered, Announce: true}
					muted := api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "aabb", VoIPToken: "ccdd", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC", MutedTargets: []string{mute}}}
					if phase == "before_queue" {
						if _, err := r.s.Register(r.ctx, "owner", "phone", muted); err != nil {
							t.Fatal(err)
						}
					}
					r.s.Deliver(r.ctx, n)
					before := 0
					if phase == "before_retry" {
						r.sender.result = domain.PushResult{Status: 503, Reason: "ServiceUnavailable"}
						if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
							t.Fatal("initial attempt did not reach provider")
						}
						before = 1
						r.clock.now = r.clock.now.Add(6 * time.Second)
					}
					if phase != "before_queue" {
						if _, err := r.s.Register(r.ctx, "owner", "phone", muted); err != nil {
							t.Fatal(err)
						}
					}
					consumed := r.s.DeliverOne(r.ctx)
					if phase == "before_queue" && consumed {
						t.Fatal("muted project notice entered delivery queue")
					}
					if phase != "before_queue" && !consumed {
						t.Fatal("pending intent was not rechecked")
					}
					if len(r.sender.messages) != before {
						t.Fatalf("%s mute ignored %s for %s", mute, phase, target)
					}
				})
			}
		}
	}
}

func TestPushLegacyProjectIntentUsesQueuedActorForMute(t *testing.T) {
	r := newPush(t)
	devices, err := r.repo.Devices(r.ctx, "owner")
	if err != nil || len(devices) != 1 {
		t.Fatal("device fixture", err)
	}
	d := devices[0]
	now := r.clock.Now()
	// The previous producer rewrote project targets and omitted actor/project
	// metadata. Its durable queue record still preserves the actual actor.
	if err = r.repo.Enqueue(r.ctx, domain.PushJob{ID: "legacy", Owner: "owner", DeviceID: d.ID, Generation: d.Generation, Kind: "alert", Agent: "worker", Payload: []byte(`{"aps":{},"kind":"notice","page":"project:team","target":"project:team"}`), CreatedAt: now, DueAt: now, ExpiresAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "aabb", VoIPToken: "ccdd", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC", MutedTargets: []string{"agent:worker"}}}); err != nil {
		t.Fatal(err)
	}
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 0 {
		t.Fatal("legacy project intent bypassed actor mute")
	}
}
