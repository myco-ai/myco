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
	agents   *sqlite.AgentRepo
	tokens   *sqlite.ConsoleTokenRepo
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
	return &pushRig{s, calls, sender, clock, repo, callRepo, messages, agent, ctx, agents, sqlite.NewConsoleTokenRepo(db)}
}

func TestExecutionMessagesDoNotPushButHubWorkflowFailuresDo(t *testing.T) {
	r := newPush(t)
	r.agent.Binding.Harness = "codex"
	if err := r.agents.Save(r.ctx, r.agent); err != nil {
		t.Fatal(err)
	}
	notices, bus := newNotices(t)
	notices.SetAgents(r.agents)
	notices.AddSource(app.MessageNotices{Person: func(context.Context, string) string { return "owner" }})
	notices.AddSource(app.WorkflowNotices{})
	notices.AddSink(r.s)
	r.s.SetNoticeCheck(notices.MayPush)
	// Queue an ordinary alert first, then discover that the sender is an exec
	// node. The delivery-time check must discard old queued jobs too.
	bus.Publish(r.ctx, domain.MessageCreated{Message: &domain.Message{ID: "queued-before-upgrade", From: "worker", To: "@console:owner", Type: domain.TypeNote}})
	notices.Drain()
	r.agent.Binding.Harness = "exec"
	if err := r.agents.Save(r.ctx, r.agent); err != nil {
		t.Fatal(err)
	}
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 0 {
		t.Fatal("queued execution message reached APNs")
	}
	bus.Publish(r.ctx, domain.MessageCreated{Message: &domain.Message{ID: "new-execution-note", From: "worker", To: "@console:owner", Type: domain.TypeNote}})
	notices.Drain()
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("execution message enqueued a push")
	}
	bus.Publish(r.ctx, domain.RunChanged{Run: &domain.WorkflowRun{ID: "failed-release", WorkflowID: "release", OwnerID: "owner", Name: "Release", Status: domain.FlowFailed}})
	notices.Drain()
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
		t.Fatal("Hub workflow failure did not reach APNs")
	}
	var payload api.PushNoticeMetadata
	if err := json.Unmarshal(r.sender.messages[0].Payload, &payload); err != nil || payload.NoticeType != "run_failed" {
		t.Fatalf("wrong surviving alert: %+v %v", payload, err)
	}
}

func TestPushNoticePreferencesAndRevocation(t *testing.T) {
	r := newPush(t)
	n := &domain.Notice{ID: "notice", Seq: 1, Recipient: "owner", Target: "agent:worker", Actor: "worker", Announce: false, Subject: "Review deployment"}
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
	if m.Kind != "alert" || !strings.Contains(string(m.Payload), "Review deployment") {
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
func TestPushCallAlertUsesDurableConsentAndClaimsOnlyOneDevice(t *testing.T) {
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
	if c.NeedsApproval || c.State != "requested" {
		t.Fatal("enabled owner policy still requires per-call approval")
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
	n := &domain.Notice{ID: "project-reply", Seq: 1, Recipient: "owner", Target: "agent:worker", Actor: "worker", Project: "team", Kind: domain.NoticeAnswered, MessageID: "reply-message", Subject: "Deployment result", Announce: true}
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
	if !strings.Contains(string(r.sender.messages[0].Payload), n.Subject) {
		t.Fatal("bounded title missing from project reply push")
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

func TestVoIPCallOptInPolicyAndDelivery(t *testing.T) {
	for _, mode := range []string{"enabled", "disabled", "quiet", "muted", "quota", "revoked", "pending_mute", "mode_changed", "policy_revoked", "device_quiet", "expired"} {
		t.Run(mode, func(t *testing.T) {
			r := newPush(t)
			registration := api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", VoIPToken: "ccdd", CallMode: "voip", Locale: "zh-CN", NotificationPrefs: domain.PushPreferences{Zone: "UTC"}}
			if mode == "device_quiet" {
				registration.NotificationPrefs.QuietHours = true
				registration.NotificationPrefs.QuietFrom = 11 * 60
				registration.NotificationPrefs.QuietTo = 13 * 60
			}
			if mode == "muted" {
				registration.NotificationPrefs.MutedTargets = []string{"agent:worker"}
			}
			if _, err := r.s.Register(r.ctx, "owner", "phone", registration); err != nil {
				t.Fatal(err)
			}
			devices, err := r.repo.Devices(r.ctx, "owner")
			if err != nil || len(devices) != 1 || devices[0].Locale != "zh-CN" {
				t.Fatal("locale was not persisted", err)
			}
			if err := r.messages.Create(r.ctx, &domain.Message{ID: "voip-task", ThreadID: "voip-task", Type: domain.TypeTask, From: "@console:owner", To: "worker", Body: "Full private task body must stay off APNs", Status: domain.StatusAcked, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()}); err != nil {
				t.Fatal(err)
			}
			p := domain.DefaultCallPolicy()
			p.Enabled = mode != "disabled"
			p.Zone = "UTC"
			p.QuietFrom = 0
			p.QuietTo = 0
			if mode == "quiet" {
				p.QuietFrom = 11 * 60
				p.QuietTo = 13 * 60
			}
			if _, err := r.calls.Policy(r.ctx, "owner", &p); err != nil {
				t.Fatal(err)
			}
			if mode == "quota" {
				store, err := r.callRepo.Get(r.ctx, "owner")
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; i < 3; i++ {
					store.Calls = append(store.Calls, domain.Call{ID: fmt.Sprint("old", i), State: "ended", RangAt: r.clock.Now(), CreatedAt: r.clock.Now()})
				}
				if err := r.callRepo.Save(r.ctx, "owner", store, store.Generation); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "expired" {
				r.clock.now = r.clock.now.Add(31 * 24 * time.Hour)
			}
			call, err := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "voip-task", Reason: "请看部署结果"}, false)
			if err != nil {
				t.Fatal(err)
			}
			if call.NeedsApproval {
				t.Fatal("VoIP call requires per-call approval")
			}
			if mode == "policy_revoked" {
				p, err := r.calls.Policy(r.ctx, "owner", nil)
				if err != nil {
					t.Fatal(err)
				}
				p.Enabled = false
				if _, err := r.calls.Policy(r.ctx, "owner", p); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "revoked" {
				if err := r.s.Revoke(r.ctx, "owner", "phone"); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "pending_mute" || mode == "mode_changed" {
				if mode == "pending_mute" {
					registration.NotificationPrefs.MutedTargets = []string{"agent:worker"}
				} else {
					registration.CallMode = "off"
				}
				if _, err := r.s.Register(r.ctx, "owner", "phone", registration); err != nil {
					t.Fatal(err)
				}
			}
			r.s.DeliverOne(r.ctx)
			if mode != "enabled" {
				if len(r.sender.messages) != 0 {
					t.Fatal("policy allowed an ineligible VoIP push")
				}
				list, err := r.calls.List(r.ctx, "owner")
				if err != nil {
					t.Fatal(err)
				}
				for _, current := range list.Calls {
					if current.ID == call.ID {
						if !current.RangAt.IsZero() {
							t.Fatal("ineligible call consumed ringing quota")
						}
						if mode == "quiet" && current.Detail != "quiet_hours" || mode == "quota" && current.Detail != "daily_limit" {
							t.Fatal("wrong pre-push refusal", current.Detail)
						}
					}
				}
				return
			}
			if len(r.sender.messages) != 1 {
				t.Fatal("VoIP call did not deliver independently of ordinary alert permission")
			}
			m := r.sender.messages[0]
			var payload struct {
				APS map[string]any `json:"aps"`
				api.PushCallMetadata
			}
			if err := json.Unmarshal(m.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if m.Kind != "voip" || payload.CallID != call.ID || payload.CallUUID == "" || payload.AgentName != "worker" || payload.AgentDisplayName != "worker" || payload.Reason != "请看部署结果" || payload.TitleZH != "worker 来电" || payload.APS["alert"] != nil || strings.Contains(string(m.Payload), "Full private task body") {
				t.Fatal("incorrect VoIP caller metadata")
			}
			list, err := r.calls.List(r.ctx, "owner")
			if err != nil || list.Calls[0].State != "ringing" {
				t.Fatal("VoIP push was not claimed before sending", err)
			}
			if _, err := r.calls.Action(r.ctx, "owner", "phone", call.ID, api.CallAction{Action: "accept"}); err != nil {
				t.Fatal("cannot answer without approval", err)
			}
			if r.s.DeliverOne(r.ctx) {
				t.Fatal("VoIP push duplicated")
			}
		})
	}
}

func TestPushLocalizedNoticeTitleAndBoundedTaskSummary(t *testing.T) {
	for _, locale := range []string{"zh-CN", "zh-Hant", "en-US", ""} {
		for _, kind := range []domain.NoticeKind{domain.NoticeAnswered, domain.NoticeAsking, domain.NoticeFailed, domain.NoticeProgress} {
			t.Run(locale+"/"+string(kind), func(t *testing.T) {
				r := newPush(t)
				r.agent.DisplayName = "发布助手"
				if err := r.agents.Save(r.ctx, r.agent); err != nil {
					t.Fatal(err)
				}
				ds, err := r.repo.Devices(r.ctx, "owner")
				if err != nil {
					t.Fatal(err)
				}
				d := ds[0]
				d.Locale = locale
				d.Preferences.ProgressToo = true
				if err := r.repo.PutDevice(r.ctx, d); err != nil {
					t.Fatal(err)
				}
				n := &domain.Notice{ID: "localized", Seq: 88, Recipient: "owner", Actor: "worker", Target: "agent:worker", Kind: kind, Announce: true, Subject: "部署网站 " + strings.Repeat("字", 120) + "\nDO NOT UPLOAD THIS BODY"}
				r.s.Deliver(r.ctx, n)
				r.s.DeliverOne(r.ctx)
				if len(r.sender.messages) != 1 {
					t.Fatal("notice not sent")
				}
				var payload struct {
					APS struct {
						Alert struct{ Title, Body string } `json:"alert"`
					} `json:"aps"`
					api.PushNoticeMetadata
				}
				if err := json.Unmarshal(r.sender.messages[0].Payload, &payload); err != nil {
					t.Fatal(err)
				}
				if payload.AgentName != "发布助手" || payload.AgentDisplayName != "发布助手" || payload.APS.Alert.Title != "发布助手" || payload.NoticeType != string(kind) || len([]rune(payload.Summary)) > 101 || strings.Contains(string(r.sender.messages[0].Payload), "DO NOT UPLOAD") {
					t.Fatal("missing metadata or full body leaked")
				}
				prefix := map[domain.NoticeKind]string{domain.NoticeAnswered: "Replied", domain.NoticeAsking: "Needs your decision", domain.NoticeFailed: "Task failed", domain.NoticeProgress: "Progress"}[kind] + ": "
				if strings.HasPrefix(locale, "zh") {
					prefix = map[domain.NoticeKind]string{domain.NoticeAnswered: "回复了", domain.NoticeAsking: "需要你决定", domain.NoticeFailed: "任务失败", domain.NoticeProgress: "进展"}[kind] + "："
				}
				if payload.APS.Alert.Body != prefix+payload.Summary {
					t.Fatal("localized type and task title are not both visible", payload.APS.Alert.Body)
				}
			})
		}
	}
}

func TestPushTaskTitleDoesNotCopyReplyOrSealedContent(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		t.Run(fmt.Sprint(sealed), func(t *testing.T) {
			r := newPush(t)
			body := "Deploy the web app\nFULL TASK PRIVATE DETAILS"
			if sealed {
				body = domain.SealedPrefix + "sealed-private-body"
			}
			for _, m := range []*domain.Message{
				{ID: "title-task", ThreadID: "title-task", Type: domain.TypeTask, From: "@console:owner", To: "worker", Body: body},
				{ID: "title-reply", ThreadID: "title-task", ReplyTo: "title-task", Type: domain.TypeReply, From: "worker", To: "@console:owner", Body: "FULL ANSWER PRIVATE DETAILS"},
			} {
				m.Status = domain.StatusDone
				m.CreatedAt = r.clock.Now()
				m.UpdatedAt = r.clock.Now()
				if err := r.messages.Create(r.ctx, m); err != nil {
					t.Fatal(err)
				}
			}
			r.s.Deliver(r.ctx, &domain.Notice{ID: "title-notice", Seq: 7, Recipient: "owner", Actor: "worker", Target: "agent:worker", MessageID: "title-reply", Kind: domain.NoticeAnswered, Announce: true})
			r.s.DeliverOne(r.ctx)
			if len(r.sender.messages) != 1 {
				t.Fatal("notice not sent")
			}
			text := string(r.sender.messages[0].Payload)
			if strings.Contains(text, "PRIVATE DETAILS") || strings.Contains(text, "sealed-private-body") {
				t.Fatal("private body included")
			}
			if !sealed && !strings.Contains(text, "Deploy the web app") {
				t.Fatal("task title not included")
			}
		})
	}
}

func TestVoIPPayloadBoundsAndAuditExcludesContent(t *testing.T) {
	r := newPush(t)
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	audits := sqlite.NewAuditRepo(db)
	r.calls.SetAudit(app.NewAuditService(audits, security.IDs{}, r.clock, nil))
	r.agent.DisplayName = strings.Repeat("字", 80)
	if err := r.agents.Save(r.ctx, r.agent); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: strings.Repeat("w", 128), Environment: "production", CallMode: "voip", VoIPToken: "ccdd", Locale: "zh-CN", NotificationPrefs: domain.PushPreferences{Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.messages.Create(r.ctx, &domain.Message{ID: "bounded-call", ThreadID: "bounded-call", Type: domain.TypeTask, From: "@console:owner", To: "worker", Body: "private task body", Status: domain.StatusAcked, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	p := domain.DefaultCallPolicy()
	p.Enabled = true
	p.Zone = "UTC"
	p.QuietFrom = 0
	p.QuietTo = 0
	if _, err := r.calls.Policy(r.ctx, "owner", &p); err != nil {
		t.Fatal(err)
	}
	if _, err := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "bounded-call", Reason: strings.Repeat("原", 500)}, false); err != nil {
		t.Fatal(err)
	}
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 || len(r.sender.messages[0].Payload) > 4096 {
		t.Fatal("bounded metadata exceeds APNs budget")
	}
	entries, err := audits.List(r.ctx, domain.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, e := range entries {
		actions[e.Action] = true
		if strings.Contains(e.Detail, "原") || strings.Contains(e.Detail, "private task") {
			t.Fatal("call content leaked to audit")
		}
	}
	if !actions["call.policy"] || !actions["call.state"] {
		t.Fatal("call policy or state audit missing")
	}
}

// pushCallRig is a push rig with call policy on and a task the agent may call about.
func pushCallRig(t *testing.T) *pushRig {
	t.Helper()
	r := newPush(t)
	if err := r.messages.Create(r.ctx, &domain.Message{ID: "call-task", ThreadID: "call-task", Type: domain.TypeTask, From: "@console:owner", To: "worker", Status: domain.StatusAcked, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	p := domain.DefaultCallPolicy()
	p.Enabled, p.Zone, p.QuietFrom, p.QuietTo = true, "UTC", 0, 0
	if _, err := r.calls.Policy(r.ctx, "owner", &p); err != nil {
		t.Fatal(err)
	}
	return r
}

func callPush(t *testing.T, m domain.PushMessage) (map[string]any, api.PushCallMetadata) {
	t.Helper()
	var payload struct {
		APS map[string]any `json:"aps"`
		api.PushCallMetadata
	}
	if err := json.Unmarshal(m.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.APS, payload.PushCallMetadata
}

func TestACallRingsTheVoIPPhoneBeforeANewerAlertOnlyDevice(t *testing.T) {
	r := pushCallRig(t)
	if _, err := r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", VoIPToken: "ccdd", CallMode: "voip", Locale: "zh-CN", NotificationPrefs: domain.PushPreferences{Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	// An older iPad that can only show alerts, registered after the phone.
	if err := r.tokens.Create(r.ctx, &domain.ConsoleToken{ID: "tablet", Name: "tablet", MemberID: "owner", TokenHash: "fixture-tablet", CreatedAt: r.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	r.clock.now = r.clock.now.Add(time.Minute)
	if _, err := r.s.Register(r.ctx, "owner", "tablet", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "eeff", CallMode: "time_sensitive", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "call-task", Reason: "部署好了"}, false); err != nil {
		t.Fatal(err)
	}
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != 1 || r.sender.messages[0].Kind != "voip" || r.sender.messages[0].Device.ID != "phone" {
		t.Fatalf("the call did not ring the VoIP phone: %+v", r.sender.messages)
	}
	if r.s.DeliverOne(r.ctx) {
		t.Fatal("a second device was rung")
	}
}

func TestARefusedVoIPTokenRingsAsAnAlertInsteadOfGoingSilent(t *testing.T) {
	r := pushCallRig(t)
	if _, err := r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", AlertToken: "aabb", VoIPToken: "ccdd", CallMode: "voip", Locale: "zh-CN", NotificationPrefs: domain.PushPreferences{Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if st, err := r.s.Status(r.ctx, "owner", "phone"); err != nil || st.CallDelivery != "voip" || st.CallReregister {
		t.Fatalf("status before: %+v %v", st, err)
	}
	call, err := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "call-task", Reason: "部署好了"}, false)
	if err != nil {
		t.Fatal(err)
	}
	r.sender.result = domain.PushResult{Status: 410, Reason: "Unregistered", InvalidToken: true}
	r.s.DeliverOne(r.ctx)
	r.sender.result = domain.PushResult{Status: 200}
	if !r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 2 {
		t.Fatalf("the call was not rung again: %d pushes", len(r.sender.messages))
	}
	m := r.sender.messages[1]
	aps, meta := callPush(t, m)
	alert, _ := aps["alert"].(map[string]any)
	if m.Kind != "call_alert" || alert["title"] != "worker 来电" || alert["body"] != "部署好了" || aps["interruption-level"] != "time-sensitive" || meta.CallID != call.ID {
		t.Fatalf("fallback alert: kind %s aps %v", m.Kind, aps)
	}
	list, err := r.calls.List(r.ctx, "owner")
	if err != nil || list.Calls[0].State != "ringing" {
		t.Fatal("the call did not stay ringing", err)
	}
	if st, err := r.s.Status(r.ctx, "owner", "phone"); err != nil || st.CallDelivery != "call_alert" || !st.CallReregister {
		t.Fatalf("status after: %+v %v", st, err)
	}
	// Later calls still find the phone, as an alert.
	if ds, err := r.s.CallDevices(r.ctx, "owner"); err != nil || len(ds) != 1 {
		t.Fatal("the phone no longer takes calls", err)
	}
}

func TestARefusedVoIPTokenWithoutAlertsFailsTheCall(t *testing.T) {
	r := pushCallRig(t)
	if _, err := r.s.Register(r.ctx, "owner", "phone", api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", Environment: "sandbox", VoIPToken: "ccdd", CallMode: "voip", NotificationPrefs: domain.PushPreferences{Zone: "UTC"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.calls.Request(r.ctx, r.agent, api.CallRequest{TaskID: "call-task", Reason: "部署好了"}, false); err != nil {
		t.Fatal(err)
	}
	r.sender.result = domain.PushResult{Status: 410, Reason: "Unregistered", InvalidToken: true}
	r.s.DeliverOne(r.ctx)
	if r.s.DeliverOne(r.ctx) || len(r.sender.messages) != 1 {
		t.Fatal("a push was sent with no token left")
	}
	list, err := r.calls.List(r.ctx, "owner")
	if err != nil || list.Calls[0].State == "ringing" {
		t.Fatal("the unreachable call kept ringing", err)
	}
	if st, err := r.s.Status(r.ctx, "owner", "phone"); err != nil || st.CallDelivery != "" || !st.CallReregister {
		t.Fatalf("status: %+v %v", st, err)
	}
}
