package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

const standingPaused = "paused"

func (s *WakeService) SetWatches(w *WatchService) { s.watches = w; w.wakes = s }
func conditionWatchID(id string) string           { return "wc_" + id }

func (s *WakeService) prepareCondition(a *domain.Agent, in WakeInput, w *domain.Automation) error {
	if s.watches == nil {
		return domain.Errf(domain.CodeUnsupported, "conditional wakeups are not enabled")
	}
	if err := commandWatchAgent(a); err != nil {
		return err
	}
	if strings.TrimSpace(in.Command) == "" || len(in.Command) > 8192 || strings.ContainsRune(in.Command, 0) {
		return domain.Errf(domain.CodeInvalidArgument, "command requires 1–8192 bytes and no NUL")
	}
	if len(in.Match) > 2048 {
		return domain.Errf(domain.CodeInvalidArgument, "match is too long (max 2048 bytes)")
	}
	if _, err := regexp.Compile(in.Match); err != nil {
		return domain.Errf(domain.CodeInvalidArgument, "invalid match regular expression: %v", err)
	}
	if in.EverySec < 60 || int64(in.EverySec) > int64((1<<63-1)/time.Second/2) {
		return domain.Errf(domain.CodeInvalidArgument, "condition interval must be at least 60 seconds and fit a duration")
	}
	cooldown := 1800
	if in.CooldownSec != nil {
		cooldown = *in.CooldownSec
	}
	if cooldown < 0 || int64(cooldown) > int64((1<<63-1)/time.Second) {
		return domain.Errf(domain.CodeInvalidArgument, "cooldown must be a nonnegative duration")
	}
	w.CondCmd, w.CondMatch, w.CondEverySec, w.CooldownSec = in.Command, in.Match, in.EverySec, cooldown
	w.CondMode = "edge"
	if in.EachMatch {
		w.CondMode = "each"
	}
	return nil
}

// A distant deadline lets existing command-watch runners use the same lease
// API. Standing watches have no bounded-wait timeout; only ends bounds them.
func standingDeadline(a *domain.Automation) time.Time {
	if !a.EndsAt.IsZero() {
		return a.EndsAt
	}
	return time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
}
func (s *WakeService) syncConditionLocked(ctx context.Context, a *domain.Automation) error {
	if a.CondCmd == "" {
		return nil
	}
	agent, err := s.agents.Get(ctx, a.To)
	if err != nil {
		return err
	}
	if a.Inputs["wake_agent_id"] != agent.ID {
		return domain.Errf(domain.CodeInvalidState, "conditional wake belongs to a removed agent")
	}
	w, err := s.watches.repo.Get(ctx, conditionWatchID(a.ID))
	fresh := domain.IsCode(err, domain.CodeNotFound)
	if err != nil && !fresh {
		return err
	}
	if fresh {
		if err = commandWatchAgent(agent); err != nil {
			return err
		}
		w = &domain.Watch{ID: conditionWatchID(a.ID), Agent: string(a.To), Project: a.Project, What: a.Name, Kind: "command", Command: a.CondCmd, Match: a.CondMatch, EverySec: a.CondEverySec, MachineID: agent.MachineID, Environment: agent.Binding.Environment, Workdir: agent.Binding.Workdir, StartedAt: s.autos.clock.Now(), Deadline: standingDeadline(a), Standing: true, AutomationID: a.ID}
	}
	oldDeadline, oldChecks := w.Deadline, w.Checks
	policy, err := s.policy(ctx, agent)
	if err != nil {
		return err
	}
	state := standingPaused
	if a.Enabled && policy != "off" {
		state = domain.WatchWatching
	}
	if state == domain.WatchWatching {
		if err = commandWatchAgent(agent); err != nil {
			return err
		}
		if w.MachineID != agent.MachineID || w.Environment != agent.Binding.Environment || w.Workdir != agent.Binding.Workdir {
			return domain.Errf(domain.CodeInvalidState, "conditional wake belongs to an earlier computer or directory; remove it and create a new wakeup")
		}
	}
	if !fresh && w.State == state {
		return nil
	}
	w.State = state
	w.ClaimID, w.ClaimRunner, w.ClaimUntil = "", "", nil
	w.LastMatched = false
	w.LastRunner = ""
	w.StartedAt = s.autos.clock.Now()
	next := s.autos.clock.Now()
	if a.StartsAt.After(next) {
		next = a.StartsAt
	}
	w.NextCheckAt = &next
	if fresh {
		return s.watches.repo.Create(ctx, w)
	}
	changed, _, _, err := s.watches.repo.Save(ctx, w, oldDeadline, oldChecks, nil)
	if err != nil {
		return err
	}
	if !changed {
		return domain.Errf(domain.CodeConflict, "condition changed; try again")
	}
	return nil
}

func (s *WakeService) standingAllowed(ctx context.Context, w *domain.Watch) error {
	a, err := s.autos.repo.Get(ctx, w.AutomationID)
	if err != nil {
		return err
	}
	if a.Kind != "wake" || a.To != domain.AgentName(w.Agent) || a.CondCmd != w.Command || !a.Enabled {
		return domain.Errf(domain.CodeInvalidState, "conditional wake is paused or removed")
	}
	now := s.autos.clock.Now()
	if a.StartsAt.After(now) || !a.EndsAt.IsZero() && !now.Before(a.EndsAt) {
		return domain.Errf(domain.CodeInvalidState, "condition is outside its active period")
	}
	agent, err := s.agents.Get(ctx, a.To)
	if err != nil {
		return err
	}
	if a.Inputs["wake_agent_id"] != agent.ID {
		return domain.Errf(domain.CodePermissionDenied, "conditional wake belongs to another agent identity")
	}
	p, err := s.policy(ctx, agent)
	if err != nil {
		return err
	}
	if p == "off" {
		return domain.Errf(domain.CodePermissionDenied, "wakeups are disabled")
	}
	return nil
}

// The watch CAS consumes each check once before dispatch. Saving the edge and
// reserving cooldown first favours no replay if the Hub stops during dispatch.
func (s *WakeService) checkStanding(ctx context.Context, w *domain.Watch, oldChecks int, wasMatched bool, previous *time.Time, runner string, matched bool) (*domain.Watch, error) {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	if err := s.standingAllowed(ctx, w); err != nil {
		return nil, err
	}
	now := s.autos.clock.Now()
	gap := max(2*time.Duration(w.EverySec)*time.Second, 2*time.Minute)
	if previous == nil || now.Sub(*previous) > gap || w.LastRunner != runner {
		wasMatched = false
	}
	a, err := s.autos.repo.Get(ctx, w.AutomationID)
	if err != nil {
		return nil, err
	}
	fire := matched && (a.CondMode == "each" || !wasMatched) && (a.LastFiredAt.IsZero() || now.Sub(a.LastFiredAt) >= time.Duration(a.CooldownSec)*time.Second)
	w.LastMatched, w.LastRunner = matched, runner
	changed, _, _, err := s.watches.repo.Save(ctx, w, w.Deadline, oldChecks, nil)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, domain.Errf(domain.CodeConflict, "condition changed; read it before reporting again")
	}
	if fire {
		previousFire := a.LastFiredAt
		a.LastFiredAt = now
		if err = s.autos.repo.Save(ctx, a); err != nil {
			return nil, err
		}
		run, fireErr := s.fireLockedWithResult(ctx, a, "condition matched", w.LastResult)
		if fireErr != nil {
			return nil, fireErr
		}
		if run != nil && run.Outcome == domain.RunSkipped {
			a.LastFiredAt = previousFire
			if err = s.autos.repo.Save(ctx, a); err != nil {
				return nil, err
			}
		}
	}
	return w, nil
}

func (s *WakeService) tickStanding(ctx context.Context, w *domain.Watch) error {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	// List ran before the dispatch lock. A runner may have checked or a person
	// may have paused the wake meanwhile; never expire that stale observation.
	fresh, err := s.watches.repo.Get(ctx, w.ID)
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if fresh.State != domain.WatchWatching {
		return nil
	}
	w = fresh
	a, err := s.autos.repo.Get(ctx, w.AutomationID)
	if domain.IsCode(err, domain.CodeNotFound) {
		old := w.Checks
		if err = w.End(s.autos.clock.Now(), domain.WatchStopped, "hub", "wake removed"); err != nil {
			return err
		}
		_, _, _, err = s.watches.repo.Save(ctx, w, w.Deadline, old, nil)
		return err
	}
	if err != nil {
		return err
	}
	agent, agentErr := s.agents.Get(ctx, a.To)
	if agentErr != nil && !domain.IsCode(agentErr, domain.CodeNotFound) {
		return agentErr
	}
	if agentErr != nil || agent.ID != a.Inputs["wake_agent_id"] {
		a.Enabled = false
		a.DisabledReason = "agent removed"
		a.NextRunAt = time.Time{}
		a.UpdatedAt = s.autos.clock.Now()
		if err = s.autos.repo.Save(ctx, a); err != nil {
			return err
		}
		return s.stopConditionLocked(ctx, a)
	}
	now := s.autos.clock.Now()
	last := w.StartedAt
	if w.LastCheckAt != nil && w.LastCheckAt.After(last) {
		last = *w.LastCheckAt
	}
	if a.StartsAt.After(last) {
		last = a.StartsAt
	}
	reason := ""
	if !a.EndsAt.IsZero() && !now.Before(a.EndsAt) {
		reason = "expired"
	} else if now.Sub(last) >= 7*24*time.Hour {
		reason = "paused: runner gone"
	}
	if reason != "" {
		a.Enabled = false
		a.DisabledReason = reason
		a.NextRunAt = time.Time{}
		a.UpdatedAt = now
		if err = s.autos.repo.Save(ctx, a); err != nil {
			return err
		}
		if reason == "paused: runner gone" {
			s.bus.Publish(ctx, domain.WakeNotice{Owner: a.OwnerID, Agent: string(a.To), Key: fmt.Sprintf("wake-offline:%s:%d", a.ID, w.StartedAt.Unix()), Subject: "Conditional wakeup paused: runner has not checked for 7 days"})
		}
	}
	if a.Enabled {
		if accessErr := commandWatchAgent(agent); accessErr != nil {
			return nil
		}
		if w.MachineID != agent.MachineID || w.Environment != agent.Binding.Environment || w.Workdir != agent.Binding.Workdir {
			return nil
		}
	}
	return s.syncConditionLocked(ctx, a)
}

// A manual run requests one due check; it neither trusts a cached match nor
// resets an active claim, edge state or cooldown.
func (s *WakeService) requestConditionLocked(ctx context.Context, a *domain.Automation) error {
	if !a.Enabled {
		return domain.Errf(domain.CodeInvalidState, "resume the conditional wakeup first")
	}
	w, err := s.watches.repo.Get(ctx, conditionWatchID(a.ID))
	if err != nil {
		return err
	}
	if err = s.standingAllowed(ctx, w); err != nil {
		return err
	}
	agent, err := s.agents.Get(ctx, a.To)
	if err != nil {
		return err
	}
	if err = commandWatchAgent(agent); err != nil {
		return err
	}
	now := s.autos.clock.Now()
	if w.ClaimUntil != nil && now.Before(*w.ClaimUntil) {
		return nil
	}
	w.NextCheckAt = &now
	changed, _, _, err := s.watches.repo.Save(ctx, w, w.Deadline, w.Checks, nil)
	if err != nil {
		return err
	}
	if !changed {
		return domain.Errf(domain.CodeConflict, "condition changed; try again")
	}
	return nil
}
func (s *WakeService) stopConditionLocked(ctx context.Context, a *domain.Automation) error {
	if a.CondCmd == "" {
		return nil
	}
	w, err := s.watches.repo.Get(ctx, conditionWatchID(a.ID))
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if w.State != domain.WatchWatching && w.State != standingPaused {
		return nil
	}
	now := s.autos.clock.Now()
	w.State, w.EndedAt, w.Outcome = domain.WatchStopped, &now, "wake removed"
	w.ClaimID, w.ClaimRunner, w.ClaimUntil = "", "", nil
	changed, _, _, err := s.watches.repo.Save(ctx, w, w.Deadline, w.Checks, nil)
	if err != nil {
		return err
	}
	if !changed {
		return domain.Errf(domain.CodeConflict, "condition changed; try again")
	}
	return nil
}

// Condition exposes only the bounded, redacted line, never full command output.
func (s *WakeService) Condition(ctx context.Context, a *domain.Automation) (*domain.Watch, string) {
	if s.watches == nil || a.CondCmd == "" {
		return nil, ""
	}
	w, err := s.watches.repo.Get(ctx, conditionWatchID(a.ID))
	if err != nil {
		return nil, "unavailable"
	}
	if !a.Enabled {
		return w, "paused"
	}
	agent, err := s.agents.Get(ctx, a.To)
	if err != nil || agent.ID != a.Inputs["wake_agent_id"] {
		return w, "unavailable"
	}
	p, err := s.policy(ctx, agent)
	if err != nil {
		return w, "unavailable"
	}
	if p == "off" {
		return w, "policy_off"
	}
	now := s.autos.clock.Now()
	if a.StartsAt.After(now) {
		return w, "not_started"
	}
	gap := max(2*time.Duration(w.EverySec)*time.Second, 2*time.Minute)
	if w.LastCheckAt == nil || now.Sub(*w.LastCheckAt) > gap {
		return w, "waiting_for_runner"
	}
	return w, ""
}
