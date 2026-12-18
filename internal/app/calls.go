package app

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// CallService owns delivery policy. CLI clients submit intent, never recipients,
// numbers, policy changes, or effective priority. A voice call grants no tools.
type CallService struct {
	repo          domain.CallRepository
	agents        domain.AgentRepository
	messages      domain.MessageRepository
	ids           IDGenerator
	clock         Clock
	bus           *EventBus
	audit         *AuditService
	pushDevices   func(context.Context, string) ([]string, error)
	outcomeQueued func(domain.AgentName)
}

func NewCallService(r domain.CallRepository, a domain.AgentRepository, m domain.MessageRepository, ids IDGenerator, clock Clock, bus *EventBus) *CallService {
	return &CallService{repo: r, agents: a, messages: m, ids: ids, clock: clock, bus: bus}
}

func (s *CallService) SetAudit(a *AuditService) { s.audit = a }

// SetOutcomeDelivery enables the usual inbox long-poll and runner wake path.
func (s *CallService) SetOutcomeDelivery(messages *MessageService) {
	s.outcomeQueued = messages.queued
}

// SetPushDevices supplies authenticated, registered VoIP devices. It is wired
// before serving; registration does not bypass the person's call policy.
func (s *CallService) SetPushDevices(fn func(context.Context, string) ([]string, error)) {
	s.pushDevices = fn
}
func (s *CallService) pushPresent(ctx context.Context, owner, device string) bool {
	if s.pushDevices == nil {
		return false
	}
	ds, err := s.pushDevices(ctx, owner)
	if err != nil {
		return false
	}
	return device == "" && len(ds) > 0 || slices.Contains(ds, device)
}
func (s *CallService) Name() string { return "calls" }

// The existing notice pipeline carries approval requests and failed deliveries.
func (s *CallService) Notices(_ context.Context, e domain.Event) NoticeChange {
	v, ok := e.(domain.CallChanged)
	if !ok {
		return NoticeChange{}
	}
	c := v.Call
	if c.State == "requested" && c.NeedsApproval || c.State == "failed" || c.State == "timed_out" {
		return NoticeChange{Add: []*domain.Notice{{Recipient: c.Owner, Key: "call:" + c.ID, Kind: domain.NoticeStuck, Ref: c.TaskID, Target: "agent:" + c.Agent, Actor: c.Agent, Subject: "Call request · " + c.Agent, MessageID: c.TaskID}}}
	}
	return NoticeChange{Resolve: []NoticeSettled{{Key: "call:" + c.ID}}}
}

// An ordinary notice never escalates into a call. A call requires explicit
// agent intent; Changed withdraws calls when their task/question is settled.
func (s *CallService) Deliver(context.Context, *domain.Notice) {}
func (s *CallService) Changed(ctx context.Context, owner string) {
	_, _ = s.change(ctx, owner, false, nil)
}
func terminal(m *domain.Message) bool {
	return m.Status == domain.StatusDone || m.Status == domain.StatusFailed
}

// change serializes a person's quota, claims and policy with database CAS.
func (s *CallService) change(ctx context.Context, owner string, dry bool, fn func(*domain.CallStore, time.Time) error) (*domain.CallStore, error) {
	for attempt := 0; attempt < 12; attempt++ {
		v, err := s.repo.Get(ctx, owner)
		if err != nil {
			return nil, err
		}
		expected := v.Generation
		previous := *v
		previous.Calls = slices.Clone(v.Calls)
		previous.Devices = slices.Clone(v.Devices)
		previous.Policy.Grants = slices.Clone(v.Policy.Grants)
		previous.Policy.QuietEditors = slices.Clone(v.Policy.QuietEditors)
		now := s.clock.Now()
		before := map[string]string{}
		activeBefore := map[string]bool{}
		for _, c := range v.Calls {
			before[c.ID] = c.State + fmt.Sprint(c.NeedsApproval)
			activeBefore[c.ID] = c.Active()
		}
		s.reconcile(ctx, v, owner, now)
		if fn != nil {
			if err = fn(v, now); err != nil {
				return nil, err
			}
		}
		if dry {
			return v, nil
		}
		for i := range v.Calls {
			c := &v.Calls[i]
			wasActive, existed := activeBefore[c.ID]
			if callTerminal(*c) && (!existed || wasActive) {
				c.OutcomePending = true
			}
		}
		if reflect.DeepEqual(previous, *v) {
			s.deliverOutcomes(ctx, owner, v)
			return v, nil
		}
		if err = s.repo.Save(ctx, owner, v, expected); err != nil {
			if domain.IsCode(err, domain.CodeConflict) {
				continue
			}
			return nil, err
		}
		for _, c := range v.Calls {
			if before[c.ID] != c.State+fmt.Sprint(c.NeedsApproval) {
				s.audit.Record(ctx, Actor{}, "call.state", c.ID, fmt.Sprintf("state=%s channel=%s urgency=%s", c.State, c.Channel, c.Urgency))
				s.bus.Publish(ctx, domain.CallChanged{Call: c})
			}
		}
		s.deliverOutcomes(ctx, owner, v)
		return v, nil
	}
	return nil, domain.Errf(domain.CodeConflict, "call queue is busy; retry later")
}
func (s *CallService) reconcile(ctx context.Context, v *domain.CallStore, owner string, now time.Time) {
	devices := v.Devices[:0]
	for _, d := range v.Devices {
		if now.Before(d.Until) {
			devices = append(devices, d)
		}
	}
	v.Devices = devices
	for i := range v.Calls {
		c := &v.Calls[i]
		if !c.Active() {
			continue
		}
		state, detail := "", ""
		a, err := s.agents.Get(ctx, domain.AgentName(c.Agent))
		if err != nil || a.ID != c.AgentID || a.Owner != owner {
			state, detail = "cancelled", "ownership_changed"
		}
		m, err := s.messages.Get(ctx, c.TaskID)
		if err != nil {
			if !domain.IsCode(err, domain.CodeNotFound) {
				continue
			}
			state, detail = "cancelled", "task_unavailable"
		} else if string(m.To) != c.Agent || c.QuestionID != "" && m.Asking != c.QuestionID || !c.InitialTerminal && terminal(m) || c.Event == "task_failed" && m.Status != domain.StatusFailed {
			state, detail = "cancelled", "task_settled"
		}
		// Enabling calls is durable consent for ordinary calls, including old
		// pending requests created before this policy replaced per-call approval.
		c.NeedsApproval = false
		g := callGrant(v.Policy, *c)
		if state == "" && !c.HumanApproved && (c.Urgency == "urgent" && (g == nil || !g.Urgent) || c.Detail == "quiet_hours_override" && (g == nil || !g.BypassQuiet)) {
			if c.State == "requested" {
				c.Urgency = "normal"
			} else {
				state, detail = "cancelled", "authorization_revoked"
			}
		}
		if state == "" && !v.Policy.Enabled {
			state, detail = "cancelled", "disabled"
		}
		if state == "" && c.State != "connected" && !now.Before(c.ExpiresAt) {
			state, detail = "timed_out", "expired"
		}
		if state == "" && c.State == "requested" && len(v.Devices) == 0 && !s.pushPresent(ctx, owner, "") {
			state, detail = "failed", "desktop_offline"
		}
		if state == "" && c.Device != "" && !now.Before(c.LeaseUntil) {
			state, detail = "failed", "desktop_offline"
		}
		if state == "" && c.State == "connected" && now.Sub(c.ConnectedAt) >= time.Hour {
			state, detail = "ended", "duration_limit"
		}
		if state != "" {
			c.State = state
			c.Detail = detail
			c.NeedsApproval = false
			c.UpdatedAt = now
		}
	}
	// Keep a bounded metadata history. Rejected event tombstones survive for the
	// whole task so that retrying a CLI request cannot redial that question.
	kept := v.Calls[:0]
	for _, c := range v.Calls {
		if c.Active() || c.OutcomePending || now.Sub(c.CreatedAt) < 30*24*time.Hour {
			kept = append(kept, c)
			continue
		}
		if m, e := s.messages.Get(ctx, c.TaskID); e == nil && !terminal(m) {
			kept = append(kept, c)
		}
	}
	v.Calls = kept
}
func (s *CallService) Sweep(ctx context.Context) {
	owners, err := s.repo.Owners(ctx)
	if err != nil {
		return
	}
	for _, owner := range owners {
		if ctx.Err() != nil {
			return
		}
		_, _ = s.change(ctx, owner, false, nil)
	}
}

// PendingPushCalls recovers authorized intents committed just before a Hub
// restart or a cancelled request context prevented the event from being queued.
func (s *CallService) PendingPushCalls(ctx context.Context) []domain.Call {
	owners, err := s.repo.Owners(ctx)
	if err != nil {
		return nil
	}
	var out []domain.Call
	for _, owner := range owners {
		if ctx.Err() != nil {
			break
		}
		v, err := s.change(ctx, owner, false, nil)
		if err != nil {
			continue
		}
		for _, c := range v.Calls {
			if c.State == "requested" && !c.NeedsApproval {
				out = append(out, c)
			}
		}
	}
	return out
}
func (s *CallService) Run(ctx context.Context) {
	s.Sweep(ctx)
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep(ctx)
		}
	}
}
func callGrant(p domain.CallPolicy, c domain.Call) *domain.CallGrant {
	for i := range p.Grants {
		g := &p.Grants[i]
		channel := g.Channel
		if channel == "" {
			channel = "app_call"
		}
		if channel == c.Channel && g.AgentID == c.AgentID && g.Event == c.Event {
			return g
		}
	}
	return nil
}
func (s *CallService) Request(ctx context.Context, by *domain.Agent, in api.CallRequest, dry bool) (*domain.Call, error) {
	if by == nil || by.Owner == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "only an owned agent can request a call")
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len([]rune(in.Reason)) > 500 || strings.ContainsAny(in.Reason, "\x00\r\n") {
		return nil, domain.Errf(domain.CodeInvalidArgument, "reason must be one line of 1–500 characters")
	}
	if in.Channel == "" {
		in.Channel = "auto"
	}
	if in.Channel != "auto" && in.Channel != "app_call" && in.Channel != "phone" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "channel must be auto, app_call or phone")
	}
	if in.Urgency == "" {
		in.Urgency = "normal"
	}
	if in.Urgency != "normal" && in.Urgency != "urgent" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "urgency must be normal or urgent")
	}
	m, err := s.messages.Get(ctx, in.TaskID)
	if err != nil {
		return nil, err
	}
	if m.Type != domain.TypeTask || m.To != by.Name {
		return nil, domain.Errf(domain.CodePermissionDenied, "call must refer to this agent's task")
	}
	event := "task_update"
	if m.Status == domain.StatusFailed {
		event = "task_failed"
	}
	if m.Asking != "" {
		event = "question"
	}
	if m.Status == domain.StatusDone {
		return nil, domain.Errf(domain.CodeInvalidState, "task is already complete")
	}
	id := s.ids.New("call")
	var out domain.Call
	_, err = s.change(ctx, by.Owner, dry, func(v *domain.CallStore, now time.Time) error {
		// A fresh identity/owner check also covers long-lived authentication objects.
		a, e := s.agents.Get(ctx, by.Name)
		if e != nil {
			return e
		}
		if a.ID != by.ID || a.Owner != by.Owner {
			return domain.Errf(domain.CodePermissionDenied, "agent ownership changed")
		}
		current, e := s.messages.Get(ctx, m.ID)
		if e != nil {
			return e
		}
		if current.Asking != m.Asking || current.Status != m.Status {
			return domain.Errf(domain.CodeConflict, "task changed; reload before requesting a call")
		}
		channel := in.Channel
		if channel == "auto" {
			channel = "app_call"
		}
		active := 0
		for i, c := range v.Calls {
			if c.Active() {
				active++
			}
			if c.Channel != channel || c.AgentID != by.ID || c.TaskID != m.ID {
				continue
			}
			sameEvent := c.QuestionID == m.Asking && c.Event == event
			recent := c.CreatedAt
			if c.RangAt.After(recent) {
				recent = c.RangAt
			}
			quiet := domain.QuietHours{From: v.Policy.QuietFrom, To: v.Policy.QuietTo, Zone: v.Policy.Zone}
			retryAvailable := false
			if c.RangAt.IsZero() && c.State == "failed" && v.Policy.Enabled {
				switch c.Detail {
				case "quiet_hours":
					retryAvailable = !quiet.Covers(now)
				case "disabled", "desktop_offline":
					retryAvailable = len(v.Devices) > 0 || s.pushPresent(ctx, by.Owner, "")
				}
			}
			if c.Active() || sameEvent && c.State == "rejected" || !c.RangAt.IsZero() && now.Sub(c.RangAt) < 30*time.Minute || sameEvent && !retryAvailable && now.Sub(recent) < 30*time.Minute {
				if c.State == "requested" && refuseQuietCall(&c, v.Policy, now) {
					v.Calls[i] = c
				}
				out = c
				return nil
			}
		}
		if len(v.Calls) >= 10000 {
			return domain.Errf(domain.CodeConflict, "call history is full; use ordinary notices")
		}
		out = domain.Call{ID: id, Owner: by.Owner, Agent: string(by.Name), AgentID: by.ID, TaskID: m.ID, QuestionID: m.Asking, Event: event, Reason: in.Reason, Channel: "app_call", Urgency: "normal", State: "requested", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(10 * time.Minute), InitialTerminal: terminal(m)}
		if g := callGrant(v.Policy, out); in.Urgency == "urgent" && g != nil && g.Urgent {
			out.Urgency = "urgent"
		}
		switch {
		case in.Channel == "phone":
			out.Channel = "phone"
			out.State = "failed"
			out.Detail = "channel_not_configured"
			out.Urgency = "normal"
		case !v.Policy.Enabled:
			out.State = "failed"
			out.Detail = "disabled"
			out.Urgency = "normal"
		case refuseQuietCall(&out, v.Policy, now):
			// Return the refusal before queuing delivery or asking a device to ring.
		case len(v.Devices) == 0 && !s.pushPresent(ctx, by.Owner, ""):
			out.State = "failed"
			out.Detail = "desktop_offline"
			out.Urgency = "normal"
		case active >= 3:
			out.State = "failed"
			out.Detail = "queue_full"
			out.Urgency = "normal"
		}
		v.Calls = append(v.Calls, out)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func (s *CallService) Policy(ctx context.Context, owner string, in *domain.CallPolicy) (*domain.CallPolicy, error) {
	return s.policy(ctx, Actor{}, owner, in)
}

// PolicyAs records the authenticated human who changes consent/delegation.
func (s *CallService) PolicyAs(ctx context.Context, by Actor, owner string, in *domain.CallPolicy) (*domain.CallPolicy, error) {
	if by.Agent != nil || by.Via != nil || by.Member == nil && !by.Admin || by.Member != nil && by.Member.ID != owner {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the owner can change call consent or editor permissions")
	}
	return s.policy(ctx, by, owner, in)
}
func (s *CallService) policy(ctx context.Context, by Actor, owner string, in *domain.CallPolicy) (*domain.CallPolicy, error) {
	if in == nil {
		v, e := s.repo.Get(ctx, owner)
		if e != nil {
			return nil, e
		}
		if v.Policy.Grants == nil {
			v.Policy.Grants = []domain.CallGrant{}
		}
		if v.Policy.QuietEditors == nil {
			v.Policy.QuietEditors = []domain.CallQuietEditor{}
		}
		v.Policy.DailyLimit = v.Policy.EffectiveDailyLimit()
		v.Policy.UsedToday = rangToday(v, s.clock.Now())
		return &v.Policy, nil
	}
	in.UsedToday = 0
	if in.Grants == nil {
		in.Grants = []domain.CallGrant{}
	}
	if _, err := time.LoadLocation(in.Zone); err != nil {
		return nil, domain.Errf(domain.CodeInvalidArgument, "choose a valid IANA time zone")
	}
	if in.QuietFrom < 0 || in.QuietFrom >= 1440 || in.QuietTo < 0 || in.QuietTo >= 1440 || len(in.Grants) > 200 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid call policy")
	}
	if in.DailyLimit < 0 || in.DailyLimit > 100 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "daily call limit must be between 1 and 100; omit it to keep the current limit")
	}
	for i, g := range in.Grants {
		if g.Channel == "" {
			g.Channel = "app_call"
		}
		if g.Channel != "app_call" {
			return nil, domain.Errf(domain.CodeUnsupported, "phone channel is not configured")
		}
		in.Grants[i].Channel = g.Channel
		a, e := s.agents.Get(ctx, domain.AgentName(g.Agent))
		if e != nil || a.Owner != owner {
			return nil, domain.Errf(domain.CodePermissionDenied, "call grants must name your own agents")
		}
		if g.Event != "question" && g.Event != "task_failed" && g.Event != "task_update" || g.BypassQuiet && !g.Urgent {
			return nil, domain.Errf(domain.CodeInvalidArgument, "invalid call grant")
		}
		if g.AgentID != "" && g.AgentID != a.ID {
			return nil, domain.Errf(domain.CodeConflict, "agent identity changed; remove the old grant first")
		}
		in.Grants[i].AgentID = a.ID
	}
	if len(in.QuietEditors) > 200 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "too many quiet-hours editors")
	}
	for i, editor := range in.QuietEditors {
		a, err := s.agents.Get(ctx, domain.AgentName(editor.Agent))
		if err != nil || a.Owner != owner {
			return nil, domain.Errf(domain.CodePermissionDenied, "quiet-hours editors must be your own agents")
		}
		if editor.AgentID != "" && editor.AgentID != a.ID {
			return nil, domain.Errf(domain.CodeConflict, "agent identity changed; remove the old quiet-hours permission first")
		}
		in.QuietEditors[i].AgentID = a.ID
	}
	var editorsBefore, editorsAfter string
	previousLimit := 0
	v, e := s.change(ctx, owner, false, func(v *domain.CallStore, now time.Time) error {
		if in.Version != v.Policy.Version {
			return domain.Errf(domain.CodeConflict, "call policy changed; reopen settings before saving")
		}
		next := *in
		if next.QuietEditors == nil {
			next.QuietEditors = slices.Clone(v.Policy.QuietEditors)
		}
		editorsBefore, editorsAfter = fmt.Sprint(v.Policy.QuietEditors), fmt.Sprint(next.QuietEditors)
		previousLimit = v.Policy.EffectiveDailyLimit()
		// Older clients omit this field when saving unrelated consent settings.
		if next.DailyLimit == 0 {
			next.DailyLimit = previousLimit
		}
		next.Version++
		v.Policy = next
		s.reconcile(ctx, v, owner, now)
		return nil
	})
	if e != nil {
		return nil, e
	}
	s.audit.Record(ctx, by, "call.policy", owner, fmt.Sprintf("enabled=%t version=%d daily_limit_before=%d daily_limit_after=%d", v.Policy.Enabled, v.Policy.Version, previousLimit, v.Policy.EffectiveDailyLimit()))
	if editorsBefore != editorsAfter {
		s.audit.Record(ctx, by, "call.quiet_editors", owner, fmt.Sprintf("before=%s after=%s version=%d", editorsBefore, editorsAfter, v.Policy.Version))
	}
	v.Policy.UsedToday = rangToday(v, s.clock.Now())
	return &v.Policy, nil
}
func (s *CallService) Presence(ctx context.Context, owner, device string, available bool) (*api.CallList, error) {
	if device == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "a personal console device is required")
	}
	v, e := s.change(ctx, owner, false, func(v *domain.CallStore, now time.Time) error {
		ds := v.Devices[:0]
		for _, d := range v.Devices {
			if d.ID != device {
				ds = append(ds, d)
			}
		}
		v.Devices = ds
		if available {
			if len(v.Devices) >= 32 {
				return domain.Errf(domain.CodeConflict, "too many call devices")
			}
			v.Devices = append(v.Devices, domain.CallDevice{ID: device, Until: now.Add(25 * time.Second)})
		}
		for i := range v.Calls {
			c := &v.Calls[i]
			if c.Device == device && c.Active() {
				if available {
					c.LeaseUntil = now.Add(25 * time.Second)
				} else {
					c.State = "failed"
					c.Detail = "desktop_unavailable"
					c.UpdatedAt = now
				}
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	out := &api.CallList{Calls: []api.Call{}}
	for _, c := range v.Calls {
		if c.Active() && (c.Device == "" || c.Device == device) {
			out.Calls = append(out.Calls, c)
		}
	}
	return out, nil
}
func (s *CallService) List(ctx context.Context, owner string) (*api.CallList, error) {
	v, e := s.change(ctx, owner, false, nil)
	if e != nil {
		return nil, e
	}
	out := &api.CallList{Calls: []api.Call{}}
	for i := len(v.Calls) - 1; i >= 0 && len(out.Calls) < 100; i-- {
		out.Calls = append(out.Calls, v.Calls[i])
	}
	return out, nil
}
func (s *CallService) Action(ctx context.Context, owner, device, id string, in api.CallAction) (*domain.Call, error) {
	var out domain.Call
	_, e := s.change(ctx, owner, false, func(v *domain.CallStore, now time.Time) error {
		at := -1
		for i := range v.Calls {
			if v.Calls[i].ID == id {
				at = i
				break
			}
		}
		if at < 0 {
			return domain.Errf(domain.CodeNotFound, "call not found")
		}
		c := &v.Calls[at]
		out = *c
		// Terminal callbacks are idempotent; they can never restart a call.
		if !c.Active() {
			return nil
		}
		if c.Device != "" && c.Device != device && in.Action != "cancel" {
			return domain.Errf(domain.CodeConflict, "another desktop is handling this call")
		}
		switch in.Action {
		case "approve":
			if c.State != "requested" || !c.NeedsApproval {
				return nil
			}
			if !v.Policy.Enabled {
				return domain.Errf(domain.CodePermissionDenied, "enable App calls first")
			}
			if in.BypassQuiet && !in.Urgent {
				return domain.Errf(domain.CodeInvalidArgument, "quiet-hours override requires explicit urgent approval")
			}
			c.NeedsApproval = false
			c.HumanApproved = true
			if in.Urgent {
				c.Urgency = "urgent"
			}
			if in.BypassQuiet {
				c.Detail = "quiet_override_approved"
			}
		case "ring":
			if c.State != "requested" {
				return nil
			}
			if c.NeedsApproval {
				return domain.Errf(domain.CodePermissionDenied, "this call needs your approval")
			}
			present := false
			for _, d := range v.Devices {
				if d.ID == device && now.Before(d.Until) {
					present = true
				}
			}
			push := s.pushPresent(ctx, owner, device)
			if !present && !push {
				return domain.Errf(domain.CodeInvalidState, "desktop is unavailable")
			}
			loc, err := time.LoadLocation(v.Policy.Zone)
			if err != nil {
				return err
			}
			today := now.In(loc).Format("2006-01-02")
			count := 0
			for _, old := range v.Calls {
				if !old.RangAt.IsZero() && old.RangAt.In(loc).Format("2006-01-02") == today {
					count++
				}
				if old.ID != c.ID && (old.State == "ringing" || old.State == "connected") {
					return domain.Errf(domain.CodeConflict, "another call is active")
				}
			}
			if count >= v.Policy.EffectiveDailyLimit() {
				c.State = "failed"
				c.Detail = "daily_limit"
				break
			}
			bypass := callBypassesQuiet(v.Policy, *c)
			q := domain.QuietHours{From: v.Policy.QuietFrom, To: v.Policy.QuietTo, Zone: v.Policy.Zone}
			if q.Covers(now) && !bypass {
				refuseQuietCall(c, v.Policy, now)
				break
			}
			if q.Covers(now) && bypass {
				c.Detail = "quiet_hours_override"
			}
			c.State = "ringing"
			c.Device = device
			c.RangAt = now
			c.ExpiresAt = now.Add(time.Minute)
			c.LeaseUntil = now.Add(25 * time.Second)
			if push {
				c.LeaseUntil = c.ExpiresAt
			}
		case "accept":
			if c.State == "connected" && c.Device == device {
				out = *c
				return nil
			}
			if c.State != "ringing" || c.Device != device {
				return domain.Errf(domain.CodeInvalidState, "call is not ringing on this desktop")
			}
			c.State = "connected"
			c.ConnectedAt = now
			c.ExpiresAt = now.Add(time.Hour)
			c.LeaseUntil = now.Add(25 * time.Second)
		case "reject":
			c.State = "rejected"
			c.NeedsApproval = false
		case "cancel":
			c.State = "cancelled"
			c.NeedsApproval = false
		case "end":
			if c.State != "connected" {
				return domain.Errf(domain.CodeInvalidState, "call is not connected")
			}
			c.State = "ended"
		case "fail":
			c.State = "failed"
			c.Detail = "desktop_unavailable"
			c.NeedsApproval = false
		default:
			return domain.Errf(domain.CodeInvalidArgument, "unknown call action")
		}
		c.UpdatedAt = now
		out = *c
		return nil
	})
	if e != nil {
		return nil, e
	}
	return &out, nil
}

// Connected is checked by the local voice bridge, independently of UI state.
func (s *CallService) Connected(ctx context.Context, owner, device, id string) (*domain.Call, error) {
	v, e := s.change(ctx, owner, false, nil)
	if e != nil {
		return nil, e
	}
	for _, c := range v.Calls {
		if c.ID == id {
			if c.State != "connected" || c.Device != device {
				return nil, domain.Errf(domain.CodeInvalidState, "call is not connected on this desktop")
			}
			return &c, nil
		}
	}
	return nil, domain.Errf(domain.CodeNotFound, "call not found")
}

// rangToday counts the calls that rang today in the policy's time zone, the
// count the daily limit is checked against.
func rangToday(v *domain.CallStore, now time.Time) int {
	loc, err := time.LoadLocation(v.Policy.Zone)
	if err != nil {
		return 0
	}
	today := now.In(loc).Format("2006-01-02")
	count := 0
	for _, c := range v.Calls {
		if !c.RangAt.IsZero() && c.RangAt.In(loc).Format("2006-01-02") == today {
			count++
		}
	}
	return count
}
