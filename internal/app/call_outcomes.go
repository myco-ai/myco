package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func callTerminal(c domain.Call) bool {
	switch c.State {
	case "ended", "rejected", "timed_out", "failed", "cancelled":
		return true
	}
	return false
}

func callStatus(c domain.Call) *api.CallStatus {
	out := &api.CallStatus{Call: c, Outcome: c.State, OutcomeAt: c.UpdatedAt}
	switch c.State {
	case "requested":
		out.Summary = "Call requested; it has not connected."
	case "ringing":
		out.Summary = "Ringing; the owner has not answered."
	case "connected":
		out.OutcomeAt = c.ConnectedAt
		out.Summary = "The owner answered; the call is connected."
	case "ended":
		if !c.ConnectedAt.IsZero() {
			out.Outcome = "connected"
			out.Summary = "The owner answered and the call has ended."
		} else {
			out.Summary = "The call ended without a confirmed connection."
		}
	case "rejected":
		out.Summary = "Declined: the owner rejected the call. Do not redial this event."
	case "timed_out":
		out.Outcome = "missed"
		out.Summary = "Missed: the call expired without an answer. Use an ordinary message or try later under the owner's policy."
	case "cancelled":
		out.Summary = "The call was cancelled; check the detail before choosing another channel."
	case "failed":
		out.Summary = "The call failed; check the detail and use an ordinary message if needed."
		if c.Detail == "quiet_hours" {
			out.Outcome = "quiet_hours"
			out.Summary = "Quiet hours: call not placed."
			if !c.QuietUntil.IsZero() {
				out.Summary += fmt.Sprintf(" You may request a new call after %s (%s), subject to current policy and limits.", c.QuietUntil.Format(time.RFC3339), c.QuietZone)
			}
		}
	}
	if !c.ConnectedAt.IsZero() {
		out.Summary += " Connecting is not approval of any task, question or tool action."
	}
	return out
}

// Status exposes only calls made by this immutable agent identity and owner.
func (s *CallService) Status(ctx context.Context, by *domain.Agent, id string) (*api.CallStatus, error) {
	if by == nil || by.Owner == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the calling agent can read call status")
	}
	a, err := s.agents.Get(ctx, by.Name)
	if err != nil || a.ID != by.ID || a.Owner != by.Owner {
		return nil, domain.Errf(domain.CodePermissionDenied, "agent ownership changed")
	}
	v, err := s.repo.Get(ctx, by.Owner)
	if err != nil {
		return nil, err
	}
	find := func(v *domain.CallStore) *domain.Call {
		for i := range v.Calls {
			c := &v.Calls[i]
			if c.ID == id && c.AgentID == by.ID && c.Agent == string(by.Name) && c.Owner == by.Owner {
				return c
			}
		}
		return nil
	}
	if find(v) == nil {
		return nil, domain.Errf(domain.CodeNotFound, "call not found for this agent")
	}
	// Apply expiration/lease checks before returning a stale active state.
	v, err = s.change(ctx, by.Owner, false, nil)
	if err != nil {
		return nil, err
	}
	if c := find(v); c != nil {
		return callStatus(*c), nil
	}
	return nil, domain.Errf(domain.CodeNotFound, "call not found for this agent")
}

// OutcomePending is saved with the terminal state, before emitting events. It
// survives a cancelled request or Hub restart. The message idempotency key and
// CAS acknowledgement tolerate concurrent sweepers and a crash after Create.
// Old terminal history has no pending marker and is never replayed on upgrade.
func (s *CallService) deliverOutcomes(ctx context.Context, owner string, v *domain.CallStore) {
	for _, c := range v.Calls {
		if !c.OutcomePending || !callTerminal(c) || ctx.Err() != nil {
			continue
		}
		if err := s.deliverOutcome(ctx, owner, c); err == nil {
			s.ackOutcome(ctx, owner, c.ID)
		}
	}
}

func (s *CallService) deliverOutcome(ctx context.Context, owner string, c domain.Call) error {
	a, err := s.agents.Get(ctx, domain.AgentName(c.Agent))
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil // Never deliver an old call to a replacement identity.
	}
	if err != nil {
		return err
	}
	if a.ID != c.AgentID || a.Owner != owner {
		return nil
	}
	task, err := s.messages.Get(ctx, c.TaskID)
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if task.Type != domain.TypeTask || string(task.To) != c.Agent {
		return nil
	}
	key := "call-result:" + c.ID
	previous, err := s.messages.FindByIdempotencyKey(ctx, AdminSender, key)
	if err == nil {
		if s.outcomeQueued != nil && previous.Status == domain.StatusQueued {
			s.outcomeQueued(previous.To)
		}
		return nil
	}
	if !domain.IsCode(err, domain.CodeNotFound) {
		return err
	}
	status := callStatus(c)
	var body strings.Builder
	fmt.Fprintf(&body, "Call result: %s\n%s\nCall: %s\nTask: %s\nState: %s\nOutcome at: %s\n", status.Outcome, status.Summary, c.ID, c.TaskID, c.State, status.OutcomeAt.Format(time.RFC3339Nano))
	if c.Detail != "" {
		fmt.Fprintf(&body, "Detail: %s\n", c.Detail)
	}
	if !c.ConnectedAt.IsZero() {
		fmt.Fprintf(&body, "Connected at: %s\n", c.ConnectedAt.Format(time.RFC3339Nano))
	}
	body.WriteString("This is delivery information only. It does not answer a pending question, approve tools, or request another call.")
	m, err := domain.NewMessage(s.ids.New("msg"), AdminSender, a.Name, domain.TypeNote, body.String(), task.ThreadID, task.ID, key, s.clock.Now())
	if err != nil {
		return err
	}
	m.Project = task.Project
	metadata, _ := json.Marshal(map[string]string{"kind": "call_result", "call_id": c.ID, "task_id": task.ID, "outcome": status.Outcome})
	m.Result = string(metadata)
	if err = s.messages.Create(ctx, m); domain.IsCode(err, domain.CodeConflict) {
		// Another sweeper may have committed the same message.
		_, err = s.messages.FindByIdempotencyKey(ctx, AdminSender, key)
	}
	if err == nil && s.outcomeQueued != nil {
		s.outcomeQueued(a.Name)
	}
	return err
}

func (s *CallService) ackOutcome(ctx context.Context, owner, id string) {
	for attempt := 0; attempt < 12; attempt++ {
		v, err := s.repo.Get(ctx, owner)
		if err != nil {
			return
		}
		found := false
		for i := range v.Calls {
			if v.Calls[i].ID == id && v.Calls[i].OutcomePending {
				v.Calls[i].OutcomePending = false
				found = true
				break
			}
		}
		if !found {
			return
		}
		if err = s.repo.Save(ctx, owner, v, v.Generation); !domain.IsCode(err, domain.CodeConflict) {
			return
		}
	}
}
