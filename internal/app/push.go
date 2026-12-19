package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// PushService is a NoticeSink. Delivery intent is durable; provider I/O runs
// outside the notice/event bus and never grants an agent additional authority.
type PushService struct {
	repo           domain.PushRepository
	sender         domain.PushSender
	calls          *CallService
	ids            IDGenerator
	clock          Clock
	audit          *AuditService
	noticeEligible func(context.Context, string, string, bool) bool
}

func NewPushService(r domain.PushRepository, s domain.PushSender, c *CallService, ids IDGenerator, clock Clock, audit *AuditService) *PushService {
	return &PushService{repo: r, sender: s, calls: c, ids: ids, clock: clock, audit: audit}
}
func (s *PushService) SetNoticeCheck(fn func(context.Context, string, string, bool) bool) {
	s.noticeEligible = fn
}
func (s *PushService) Name() string     { return "apns" }
func (s *PushService) Configured() bool { return s.sender != nil }
func (s *PushService) Status(ctx context.Context, owner, id string) (*api.PushDeviceStatus, error) {
	out := &api.PushDeviceStatus{Supported: true, Configured: s.Configured(), VoIP: true}
	if ds, err := s.repo.Devices(ctx, owner); err == nil {
		for _, d := range ds {
			if d.ID == id {
				out.CallDelivery = pushCallKind(d)
				// Apple refused its VoIP token: calls ring as alerts, or not at
				// all, until the app is opened and registers again.
				out.CallReregister = d.CallMode == "voip" && d.VoIPToken == ""
			}
		}
	}
	return out, nil
}
func (s *PushService) Register(ctx context.Context, owner, id string, in api.PushDeviceRegistration) (*api.PushDeviceStatus, error) {
	if len(in.WorkspaceID) < 1 || len(in.WorkspaceID) > 128 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "workspace_id must be 1–128 ASCII letters, digits, '.', '_' or '-'")
	}
	for _, c := range in.WorkspaceID {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-", c)) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "invalid workspace_id")
		}
	}
	if in.CallMode == "" {
		in.CallMode = "off"
	}
	if in.CallMode != "off" && in.CallMode != "time_sensitive" && in.CallMode != "voip" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "call_mode must be off, time_sensitive or voip")
	}
	if len(in.Locale) > 35 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid locale")
	}
	for _, c := range in.Locale {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return nil, domain.Errf(domain.CodeInvalidArgument, "invalid locale")
		}
	}
	if in.CallMode == "voip" && in.VoIPToken == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "VoIP calls require a VoIP device token")
	}
	p := in.NotificationPrefs
	if p.QuietFrom < 0 || p.QuietFrom >= 1440 || p.QuietTo < 0 || p.QuietTo >= 1440 || len(p.MutedTargets) > 500 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid push notification preferences")
	}
	if p.Preview != "" && p.Preview != domain.PushPreviewFull && p.Preview != domain.PushPreviewNone {
		return nil, domain.Errf(domain.CodeInvalidArgument, "notification_prefs.preview must be full, none or empty")
	}
	if p.QuietHours && p.Zone == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "quiet hours require an IANA time zone")
	}
	if _, err := time.LoadLocation(p.Zone); err != nil {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid notification time zone")
	}
	for _, target := range p.MutedTargets {
		if len(target) > 256 || strings.ContainsAny(target, "\x00\r\n") || !(strings.HasPrefix(target, "agent:") || strings.HasPrefix(target, "project:")) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "invalid muted notification target")
		}
	}
	if in.CallMode == "time_sensitive" && (in.AlertToken == "" || !p.Enabled) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "incoming call alerts require enabled alert notifications")
	}
	if in.Environment != "sandbox" && in.Environment != "production" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "environment must be sandbox or production")
	}
	for _, v := range []string{in.AlertToken, in.VoIPToken} {
		if v != "" && !pushToken(v) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "invalid push token")
		}
	}
	d := domain.PushDevice{Owner: owner, ID: id, Environment: in.Environment, Generation: s.ids.New("pgen"), AlertToken: strings.ToLower(in.AlertToken), VoIPToken: strings.ToLower(in.VoIPToken), UpdatedAt: s.clock.Now()}
	d.WorkspaceID, d.Locale = in.WorkspaceID, in.Locale
	d.CallMode = in.CallMode
	d.Preferences = p
	d.ExpiresAt = d.UpdatedAt.Add(30 * 24 * time.Hour)
	if err := s.repo.PutDevice(ctx, d); err != nil {
		return nil, err
	}
	return s.Status(ctx, owner, id)
}
func pushToken(v string) bool {
	if len(v) < 2 || len(v) > 512 || len(v)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}
func (s *PushService) Revoke(ctx context.Context, owner, id string) error {
	return s.repo.DeleteDevice(ctx, owner, id)
}
func (s *PushService) CallDevices(ctx context.Context, owner string) ([]string, error) {
	if !s.Configured() {
		return nil, nil
	}
	ds, err := s.repo.Devices(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, d := range ds {
		if pushCallKind(d) != "" && pushCallAllows(d, "", s.clock.Now()) {
			out = append(out, d.ID)
		}
	}
	return out, nil
}

func pushCallKind(d domain.PushDevice) string {
	if d.CallMode == "voip" && d.VoIPToken != "" {
		return "voip"
	}
	// A VoIP phone whose token Apple refused still rings, as a time-sensitive
	// alert, rather than going silent until it registers again.
	if (d.CallMode == "time_sensitive" || d.CallMode == "voip") && d.AlertToken != "" {
		return "call_alert"
	}
	return ""
}
func pushCallAllows(d domain.PushDevice, target string, now time.Time) bool {
	// A VoIP call has its own explicit opt-in; ordinary alert permission is
	// independent. Keep the same expiration, mute and quiet-hour gates.
	if d.CallMode == "voip" {
		d.Preferences.Enabled = true
	}
	return pushDeviceAllows(d, target, now)
}

func (s *PushService) Changed(context.Context, string) {}
func pushDeviceAllows(d domain.PushDevice, target string, now time.Time) bool {
	p := d.Preferences
	return now.Before(d.ExpiresAt) && p.Enabled && !slices.Contains(p.MutedTargets, target) && (!p.QuietHours || !(&domain.QuietHours{From: p.QuietFrom, To: p.QuietTo, Zone: p.Zone}).Covers(now))
}

func pushDeviceAllowsNotice(d domain.PushDevice, n api.PushNoticeMetadata, now time.Time) bool {
	if !pushDeviceAllows(d, n.Target, now) {
		return false
	}
	mutes := d.Preferences.MutedTargets
	return !(n.Actor != "" && slices.Contains(mutes, "agent:"+n.Actor) || n.Project != "" && slices.Contains(mutes, "project:"+n.Project))
}

func (s *PushService) Deliver(ctx context.Context, n *domain.Notice) {
	if !s.Configured() {
		return
	}
	ds, err := s.repo.Devices(ctx, n.Recipient)
	if err != nil {
		return
	}
	// Send only bounded caller and task-title metadata, never full task
	// bodies: the start of a message only to devices that chose previews.
	now := s.clock.Now()
	metadata := api.PushNoticeMetadata{Kind: "notice", Page: n.Target, Target: n.Target, NoticeID: n.ID, MessageID: n.MessageID, Actor: n.Actor, Project: n.Project, AgentName: s.agentName(ctx, n.Actor), NoticeType: string(n.Kind), Summary: s.noticeSummary(ctx, n)}
	metadata.AgentDisplayName = metadata.AgentName
	content := s.noticeContent(ctx, n)
	for _, d := range ds {
		if d.AlertToken == "" || !pushDeviceAllowsNotice(d, metadata, now) || n.Kind == domain.NoticeProgress && !d.Preferences.ProgressToo {
			continue
		}
		if s.noticeEligible != nil {
			if !s.noticeEligible(ctx, n.Recipient, fmt.Sprint(n.Seq), d.Preferences.ProgressToo) {
				continue
			}
		} else if !n.Announce || n.Quiet != "" {
			continue
		}
		payload := noticePayload(d, n.Kind, metadata, content)
		s.enqueue(ctx, d, "alert", fmt.Sprint(n.Seq), n.Actor, payload, now.Add(5*time.Minute))
	}
}
func (s *PushService) Observe(ctx context.Context, e domain.Event) {
	v, ok := e.(domain.CallChanged)
	if !ok || !s.Configured() {
		return
	}
	c := v.Call
	if c.State != "requested" || c.NeedsApproval {
		return
	}
	ds, err := s.repo.Devices(ctx, c.Owner)
	if err != nil {
		return
	}
	// One phone rings: a VoIP one (the full-screen call) before one that can
	// only show an alert; among each, the most recently registered.
	chosen := -1
	for i, d := range ds {
		kind := pushCallKind(d)
		if kind == "" || !pushCallAllows(d, "agent:"+c.Agent, s.clock.Now()) {
			continue
		}
		if kind == "voip" {
			chosen = i
			break
		}
		if chosen < 0 {
			chosen = i
		}
	}
	if chosen >= 0 {
		d := ds[chosen]
		// A deterministic RFC 4122 UUID lets CallKit deduplicate the same call.
		h := sha256.Sum256([]byte(c.ID))
		h[6] = h[6]&0x0f | 0x50
		h[8] = h[8]&0x3f | 0x80
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
		name := s.agentName(ctx, c.Agent)
		meta := api.PushCallMetadata{Kind: "call", CallID: c.ID, CallUUID: uuid, Agent: c.Agent, AgentName: name, AgentDisplayName: name, Reason: pushText(c.Reason, 160), TitleZH: name + " 来电", TitleEN: name + " is calling", BodyZH: "接听，与 agent 通话。", BodyEN: "Answer to talk with your agent.", WorkspaceID: d.WorkspaceID, Workspace: d.WorkspaceID, Target: "agent:" + c.Agent, Page: "agent:" + c.Agent}
		kind := pushCallKind(d)
		s.enqueue(ctx, d, kind, c.ID, c.Agent, callPayload(d, meta, kind), c.ExpiresAt)
	}
}

// callPayload is a call's push: silent for PushKit (CallKit shows it), or a
// time-sensitive alert with the caller's name.
func callPayload(d domain.PushDevice, meta api.PushCallMetadata, kind string) []byte {
	aps := map[string]any{"content-available": 1}
	if kind == "call_alert" {
		title, body := meta.TitleEN, meta.BodyEN
		if pushChinese(d.Locale) {
			title, body = meta.TitleZH, meta.BodyZH
		}
		if d.CallMode == "voip" && meta.Reason != "" {
			// Its CallKit screen would have shown the reason too.
			body = meta.Reason
		} else {
			meta.Reason = "" // Old alert-only clients keep their content-free call fallback.
		}
		aps = map[string]any{"alert": map[string]string{"title": title, "body": body}, "sound": "default", "interruption-level": "time-sensitive", "category": "MYCO_CALL"}
	}
	payload, _ := json.Marshal(struct {
		APS map[string]any `json:"aps"`
		api.PushCallMetadata
	}{aps, meta})
	return payload
}
func (s *PushService) enqueue(ctx context.Context, d domain.PushDevice, kind, ref, agent string, payload []byte, expiry time.Time) {
	h := sha256.Sum256([]byte(d.ID + "\x00" + kind + "\x00" + ref))
	now := s.clock.Now()
	j := domain.PushJob{ID: hex.EncodeToString(h[:]), Owner: d.Owner, DeviceID: d.ID, Generation: d.Generation, Kind: kind, Ref: ref, Agent: agent, Payload: payload, CreatedAt: now, DueAt: now, ExpiresAt: expiry}
	if err := s.repo.Enqueue(ctx, j); domain.IsCode(err, domain.CodeRateLimited) {
		s.audit.Record(ctx, Actor{}, "push.suppressed", j.Agent, "owner or agent delivery rate limit")
	}
}
func (s *PushService) Run(ctx context.Context) {
	if !s.Configured() {
		return
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var recovered time.Time
	for {
		if s.calls != nil && s.clock.Now().Sub(recovered) >= 10*time.Second {
			for _, c := range s.calls.PendingPushCalls(ctx) {
				s.Observe(ctx, domain.CallChanged{Call: c})
			}
			recovered = s.clock.Now()
		}
		for i := 0; i < 32 && ctx.Err() == nil; i++ {
			if !s.DeliverOne(ctx) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// DeliverOne is bounded for deterministic tests and cooperative worker shutdown.
func (s *PushService) DeliverOne(ctx context.Context) bool {
	if !s.Configured() {
		return false
	}
	now := s.clock.Now()
	j, err := s.repo.Claim(ctx, now)
	if err != nil || j == nil {
		return false
	}
	finish := func(result string, next time.Time) { _ = s.repo.Finish(ctx, *j, result, next) }
	if !now.Before(j.ExpiresAt) {
		finish("expired", now)
		return true
	}
	ds, err := s.repo.Devices(ctx, j.Owner)
	if err != nil {
		finish("", now.Add(5*time.Second))
		return true
	}
	var device *domain.PushDevice
	for i := range ds {
		if ds[i].ID == j.DeviceID && ds[i].Generation == j.Generation {
			device = &ds[i]
			break
		}
	}
	if device == nil {
		finish("revoked", now)
		return true
	}
	var payload api.PushNoticeMetadata
	_ = json.Unmarshal(j.Payload, &payload)
	if payload.Actor == "" {
		// Older persisted intents already have the actor in the queue record.
		payload.Actor = j.Agent
	}
	allowed := pushDeviceAllowsNotice(*device, payload, now)
	if j.Kind == "voip" || j.Kind == "call_alert" {
		allowed = pushCallKind(*device) == j.Kind && pushCallAllows(*device, payload.Target, now)
	}
	if !allowed {
		finish("muted_or_expired", now)
		return true
	}
	if j.Kind == "alert" && s.noticeEligible != nil && !s.noticeEligible(ctx, j.Owner, j.Ref, device.Preferences.ProgressToo) {
		finish("settled_or_muted", now)
		return true
	}
	if j.Kind == "voip" || j.Kind == "call_alert" {
		if s.calls == nil {
			finish("call_unavailable", now)
			return true
		}
		c, e := s.calls.Action(ctx, j.Owner, j.DeviceID, j.Ref, api.CallAction{Action: "ring"})
		if e != nil || c.State != "ringing" || c.Device != j.DeviceID {
			finish("call_not_eligible", now)
			return true
		}
	}
	out := s.sender.Send(ctx, domain.PushMessage{Device: *device, Kind: j.Kind, Payload: j.Payload, ExpiresAt: j.ExpiresAt, CollapseID: j.ID})
	result := "accepted"
	if out.Status != 200 {
		result = "failed:" + out.Reason
	}
	if out.InvalidToken {
		_ = s.repo.Invalidate(ctx, *device, j.Kind)
		if j.Kind == "voip" && s.ringAsAlert(ctx, *device, *j) {
			finish(result, now)
			s.audit.Record(ctx, Actor{}, "push.call_fallback", j.Ref, "voip token refused; ringing with a time-sensitive alert until the app registers again")
			return true
		}
	}
	if (j.Kind == "voip" || j.Kind == "call_alert") && out.Status != 0 && out.Status != 200 {
		_, _ = s.calls.Action(ctx, j.Owner, j.DeviceID, j.Ref, api.CallAction{Action: "fail"})
	}
	if out.Status != 200 && j.Kind == "alert" && j.Attempts < 3 && (out.Status == 0 || out.Status == 429 || out.Status >= 500) {
		delay := time.Duration(j.Attempts*j.Attempts) * 5 * time.Second
		if out.RetryAfter > delay {
			delay = out.RetryAfter
		}
		if now.Add(delay).Before(j.ExpiresAt) {
			finish("", now.Add(delay))
			return true
		}
	}
	finish(result, now)
	// Audit contains outcome and internal references only, never provider text.
	s.audit.Record(ctx, Actor{}, "push.delivery", j.Ref, fmt.Sprintf("%s status=%d result=%s", j.Kind, out.Status, result))
	return true
}

// ringAsAlert rings the same call again as a time-sensitive alert when Apple
// refused the phone's VoIP token, so the call is not lost silently.
func (s *PushService) ringAsAlert(ctx context.Context, d domain.PushDevice, j domain.PushJob) bool {
	d.VoIPToken = ""
	if pushCallKind(d) != "call_alert" || !s.clock.Now().Before(j.ExpiresAt) {
		return false
	}
	var meta api.PushCallMetadata
	if json.Unmarshal(j.Payload, &meta) != nil || meta.CallID == "" {
		return false
	}
	s.enqueue(ctx, d, "call_alert", j.Ref, j.Agent, callPayload(d, meta, "call_alert"), j.ExpiresAt)
	return true
}
