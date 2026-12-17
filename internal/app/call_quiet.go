package app

import (
	"context"
	"fmt"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func callBypassesQuiet(p domain.CallPolicy, c domain.Call) bool {
	if c.Urgency != "urgent" {
		return false
	}
	if c.HumanApproved && c.Detail == "quiet_override_approved" {
		return true
	}
	g := callGrant(p, c)
	return g != nil && g.Urgent && g.BypassQuiet
}

func refuseQuietCall(c *domain.Call, p domain.CallPolicy, now time.Time) bool {
	q := domain.QuietHours{From: p.QuietFrom, To: p.QuietTo, Zone: p.Zone}
	if !q.Covers(now) || callBypassesQuiet(p, *c) {
		return false
	}
	c.State, c.Detail = "failed", "quiet_hours"
	c.QuietUntil, c.QuietZone = q.Until(now), p.Zone
	if c.QuietZone == "" {
		c.QuietZone = "UTC"
	}
	c.NeedsApproval, c.UpdatedAt = false, now
	return true
}

func (s *CallService) quietEditor(ctx context.Context, by *domain.Agent, p domain.CallPolicy) bool {
	if by == nil || by.Owner == "" {
		return false
	}
	current, err := s.agents.Get(ctx, by.Name)
	if err != nil || current.ID != by.ID || current.Owner != by.Owner {
		return false
	}
	for _, editor := range p.QuietEditors {
		if editor.AgentID == current.ID {
			return true
		}
	}
	return false
}

// QuietPolicy deliberately cannot accept consent, quotas, grants or editor lists.
// The current immutable agent identity and delegated permission are rechecked
// in the same CAS transaction that applies an update.
func (s *CallService) QuietPolicy(ctx context.Context, by *domain.Agent, in *api.SetCallQuietHours, dry bool) (*api.CallQuietPolicy, error) {
	if by == nil || by.Owner == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "only an owned agent can read its owner's call quiet hours")
	}
	current, err := s.agents.Get(ctx, by.Name)
	if err != nil || current.ID != by.ID || current.Owner != by.Owner {
		return nil, domain.Errf(domain.CodePermissionDenied, "agent ownership changed; reload its identity before reading call quiet hours")
	}
	var before string
	var out api.CallQuietPolicy
	apply := func(v *domain.CallStore, now time.Time) error {
		allowed := s.quietEditor(ctx, by, v.Policy)
		if in != nil {
			if !allowed {
				return domain.Errf(domain.CodePermissionDenied, "your owner has not allowed this agent to change call quiet hours; ask them to grant permission in App call settings")
			}
			if in.Version != v.Policy.Version {
				return domain.Errf(domain.CodeConflict, "call policy changed; read it again before updating quiet hours")
			}
			if in.QuietFrom < 0 || in.QuietFrom >= 1440 || in.QuietTo < 0 || in.QuietTo >= 1440 {
				return domain.Errf(domain.CodeInvalidArgument, "use quiet-hour bounds between 0 and 1439")
			}
			before = fmt.Sprintf("zone=%s from=%d to=%d", v.Policy.Zone, v.Policy.QuietFrom, v.Policy.QuietTo)
			v.Policy.QuietFrom, v.Policy.QuietTo = in.QuietFrom, in.QuietTo
			v.Policy.Version++
		}
		out = api.CallQuietPolicy{Version: v.Policy.Version, QuietFrom: v.Policy.QuietFrom, QuietTo: v.Policy.QuietTo, Zone: v.Policy.Zone, CanEdit: allowed}
		return nil
	}
	if in == nil {
		v, err := s.repo.Get(ctx, by.Owner)
		if err != nil {
			return nil, err
		}
		if err := apply(v, s.clock.Now()); err != nil {
			return nil, err
		}
	} else {
		if _, err := s.change(ctx, by.Owner, dry, apply); err != nil {
			return nil, err
		}
		if !dry {
			s.audit.Record(ctx, Actor{Agent: by}, "call.quiet_hours", by.Owner, fmt.Sprintf("before=[%s] after=[zone=%s from=%d to=%d] version=%d", before, out.Zone, out.QuietFrom, out.QuietTo, out.Version))
		}
	}
	return &out, nil
}
