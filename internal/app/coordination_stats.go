package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// CoordinationService computes content-free aggregates on the Hub.
type CoordinationService struct {
	repo domain.CoordinationRepository
}

func NewCoordinationService(repo domain.CoordinationRepository) *CoordinationService {
	return &CoordinationService{repo}
}

// StatsSince accepts a positive Go duration (also days), capped at 366 days.
func StatsSince(raw string, now time.Time) (time.Time, error) {
	if raw == "" {
		raw = "7d"
	}
	if strings.HasSuffix(raw, "d") {
		raw = strings.TrimSuffix(raw, "d") + "h"
		d, e := time.ParseDuration(raw)
		if e == nil && d > 0 && d <= 366*time.Hour {
			return now.Add(-24 * d), nil
		}
		return time.Time{}, domain.Errf(domain.CodeInvalidArgument, "since must be a duration between 0 and 366d").WithSuggestion("use --since 7d or --since 24h")
	}
	d, e := time.ParseDuration(raw)
	if e != nil || d <= 0 || d > 366*24*time.Hour {
		return time.Time{}, domain.Errf(domain.CodeInvalidArgument, "since must be a duration between 0 and 366d").WithSuggestion("use --since 7d or --since 24h")
	}
	return now.Add(-d), nil
}
func SummarizeTimings(values []float64) api.TimingSummary {
	out := api.TimingSummary{Samples: len(values)}
	if len(values) == 0 {
		return out
	}
	slices.Sort(values)
	n := len(values)
	median := values[n/2]
	if n%2 == 0 {
		median = (median + values[n/2-1]) / 2
	}
	p90 := values[int(math.Ceil(.9*float64(n)))-1]
	out.MedianSeconds = &median
	out.P90Seconds = &p90
	return out
}
func statsRatio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) / float64(d)
	return &v
}
func StatsScope(f domain.CoordinationFilter) string {
	if f.Names == nil {
		return "all"
	}
	return "participant_messages"
}
func (s *CoordinationService) Agents(ctx context.Context, f domain.CoordinationFilter, agents []*domain.Agent) (*api.AgentStatsList, error) {
	tasks, err := s.repo.TaskTimings(ctx, f)
	if err != nil {
		return nil, err
	}
	out := &api.AgentStatsList{Version: 1, Since: f.Since, Until: f.Until, Scope: StatsScope(f), Agents: []api.AgentTaskStats{}}
	byAgent := map[domain.AgentName][]domain.TaskTiming{}
	for _, t := range tasks {
		byAgent[t.To] = append(byAgent[t.To], t)
	}
	for _, a := range agents {
		st := api.AgentTaskStats{Name: string(a.Name), CommonTaskTypes: []string{}}
		var elapsed, queue []float64
		for _, t := range byAgent[a.Name] {
			st.Tasks++
			if t.Done {
				st.Done++
			}
			if t.Failed {
				st.Failed++
			}
			if t.Stopped {
				st.Stopped++
			}
			if t.Redone {
				st.Redone++
			}
			if !t.Replied.IsZero() && !t.Replied.Before(t.Created) {
				elapsed = append(elapsed, t.Replied.Sub(t.Created).Seconds())
			}
			if !t.Started.IsZero() && !t.Started.Before(t.Created) {
				queue = append(queue, t.Started.Sub(t.Created).Seconds())
			}
		}
		st.SuccessRate = statsRatio(st.Done, st.Done+st.Failed+st.Stopped)
		st.RedoneShare = statsRatio(st.Redone, st.Tasks)
		st.ReceiptToReply = SummarizeTimings(elapsed)
		st.QueueWait = SummarizeTimings(queue)
		tags := append(slices.Clone(a.Capabilities), a.Labels...)
		for _, skill := range a.Skills {
			tags = append(tags, skill.Name)
		}
		for _, tag := range tags {
			if !slices.Contains(st.CommonTaskTypes, tag) {
				st.CommonTaskTypes = append(st.CommonTaskTypes, tag)
			}
		}
		slices.Sort(st.CommonTaskTypes)
		out.Agents = append(out.Agents, st)
	}
	return out, nil
}
func (s *CoordinationService) Coordinator(ctx context.Context, f domain.CoordinationFilter, name string) (*api.CoordinatorStats, error) {
	tasks, err := s.repo.TaskTimings(ctx, f)
	if err != nil {
		return nil, err
	}
	out := &api.CoordinatorStats{Version: 1, Name: name, Since: f.Since, Until: f.Until, Scope: StatsScope(f), ReassignmentMethod: "stopped_then_sent_to_another_agent_in_same_thread"}
	var elapsed []float64
	var queued, total float64
	seen := map[string]bool{}
	// Threads in which the coordinator handed out work, and the person
	// threads it finished: what it did itself against what it delegated.
	delegatedIn := map[string]bool{}
	personDone := map[string]bool{}
	for _, t := range tasks {
		if string(t.From) == name && string(t.To) != name && t.Thread != "" {
			delegatedIn[t.Thread] = true
		}
	}
	for _, t := range tasks {
		if string(t.To) == name && IsConsoleSender(t.From) && t.Done {
			personDone[t.Thread] = true
		}
		if string(t.To) == name && IsConsoleSender(t.From) && !seen[t.Thread] {
			seen[t.Thread] = true
			out.PersonTasks++
			out.PersonFollowups += t.Followups
			if !t.Replied.IsZero() {
				elapsed = append(elapsed, t.Replied.Sub(t.Created).Seconds())
			}
		}
		if string(t.From) != name {
			continue
		}
		out.DelegatedTasks++
		if t.Stopped {
			if t.Reassigned {
				out.Reassigned++
			} else {
				out.Withdrawn++
			}
		}
		if t.Started.IsZero() {
			continue
		}
		end := t.Replied
		if end.IsZero() && (t.Done || t.Failed || t.Stopped) {
			end = t.Updated
		}
		if end.IsZero() || end.Before(t.Started) {
			continue
		}
		out.QueueSamples++
		queued += t.Started.Sub(t.Created).Seconds()
		total += end.Sub(t.Created).Seconds()
	}
	for thread := range seen {
		switch {
		case delegatedIn[thread]:
			out.DelegatedThreads++
		case personDone[thread]:
			out.SelfCompleted++
		}
	}
	out.SelfShare = statsRatio(out.SelfCompleted, out.SelfCompleted+out.DelegatedThreads)
	out.ReceiptToReply = SummarizeTimings(elapsed)
	if r, ok := s.repo.(domain.DispatchOverrideRepository); ok {
		overrides, err := r.DispatchOverrides(ctx, f, domain.AgentName(name))
		if err != nil {
			return nil, err
		}
		for _, o := range overrides {
			out.Forced++
			for _, c := range o.Checks {
				if out.ForcedByCheck == nil {
					out.ForcedByCheck = map[string]int{}
				}
				out.ForcedByCheck[c]++
			}
		}
	}
	if total > 0 {
		v := queued / total
		out.DelegatedQueuedShare = &v
	}
	return out, nil
}

// RecordOverride keeps a coordinator's task sent with --force past a
// dispatch check, for stats coordinator. A repository without override
// storage records nothing.
func (s *CoordinationService) RecordOverride(ctx context.Context, o domain.DispatchOverride) error {
	if r, ok := s.repo.(domain.DispatchOverrideRepository); ok {
		return r.RecordDispatchOverride(ctx, o)
	}
	return nil
}

type PickFilter struct {
	Skill, CLI, Machine string
	// Access and Model rank agents that fit first (they exclude nobody):
	// Access is the least access the work needs (readonly < workspace <
	// full), Model part of a model's name ("opus", "gpt-6").
	Access, Model string
	Count         int
	Strict        bool
}

var pickAccessRank = map[string]int{"readonly": 1, "workspace": 2, "full": 3}

// pickQuotaRank orders quotas: known to have room, then unknown, then used up.
func pickQuotaRank(q string) int {
	switch q {
	case "available":
		return 0
	case "blocked":
		return 2
	}
	return 1
}

func skillMatch(a *domain.Agent, skill string) bool {
	if skill == "" {
		return true
	}
	if slices.Contains(a.Capabilities, skill) || slices.Contains(a.Labels, skill) {
		return true
	}
	for _, s := range a.Skills {
		if s.Name == skill {
			return true
		}
	}
	// Also skills, capabilities and skill=<x> labels in any letter case.
	return slices.Contains(SkillTags(a), strings.ToLower(strings.TrimSpace(skill)))
}
func quotaAvailability(q *domain.Quota, now time.Time) string {
	return domain.QuotaAvailability(q, now)
}
func RankAgents(agents []*domain.Agent, states map[domain.AgentName]AgentOverview, stats *api.AgentStatsList, f PickFilter, now time.Time) *api.AgentPickList {
	out := &api.AgentPickList{Version: 1, GeneratedAt: now, Scope: stats.Scope, Candidates: []api.AgentPick{}}
	by := map[string]api.AgentTaskStats{}
	for _, v := range stats.Agents {
		by[v.Name] = v
	}
	for _, a := range agents {
		cli := a.Runtime.CLI
		if cli == "" {
			cli = a.Binding.Harness
		}
		if f.CLI != "" && cli != f.CLI {
			continue
		}
		if f.Machine != "" && a.MachineID != f.Machine && a.Binding.Environment != f.Machine {
			continue
		}
		if !skillMatch(a, f.Skill) {
			continue
		}
		state := states[a.Name]
		c := api.AgentPick{Name: string(a.Name), CLI: cli, Online: state.Online, Queued: state.Queued, InProgress: state.InProgress, Quota: quotaAvailability(a.Runtime.Quota, now), Stats: by[string(a.Name)],
			Access: a.Runtime.Access, Model: a.Runtime.Model}
		c.AccessFit = f.Access == "" || pickAccessRank[c.Access] >= pickAccessRank[f.Access]
		c.ModelFit = f.Model == "" || strings.Contains(strings.ToLower(c.Model), strings.ToLower(f.Model))
		if a.Runtime.RunnerSlots != "" {
			var slots api.RunnerSlots
			if json.Unmarshal([]byte(a.Runtime.RunnerSlots), &slots) == nil && slots.MaxConcurrent > 0 && !slots.At.IsZero() && now.Sub(slots.At) <= 90*time.Second {
				free := max(0, slots.MaxConcurrent-slots.InUse)
				c.RunnerSlotsFree = &free
			}
		}
		// One running task per agent; two waiting tasks is a full queue.
		c.Available = c.Online && a.Runtime.Away == "" && c.Quota != "blocked" && c.Queued < 2
		if f.Strict && !c.Available {
			continue
		}
		c.Score = 100 - 20*float64(c.Queued) - 15*float64(c.InProgress+state.Held+state.Stale)
		if f.Skill != "" {
			c.Score += 10
		}
		if c.RunnerSlotsFree != nil {
			if *c.RunnerSlotsFree == 0 {
				c.Score -= 20
			} else {
				c.Score += float64(min(*c.RunnerSlotsFree, 4)) * 2
			}
		}
		if c.Quota == "unknown" {
			c.Score -= 5
		}
		if c.Stats.SuccessRate != nil {
			c.Score += 20 * (*c.Stats.SuccessRate - .5)
		}
		if d := c.Stats.ReceiptToReply.MedianSeconds; d != nil {
			c.Score -= math.Min(10, math.Log1p(*d)/2)
		}
		slots := "unknown"
		if c.RunnerSlotsFree != nil {
			slots = fmt.Sprint(*c.RunnerSlotsFree)
		}
		c.Reason = fmt.Sprintf("online=%t queued=%d active=%d slots_free=%s quota=%s held=%d stale=%d", c.Online, c.Queued, c.InProgress, slots, c.Quota, state.Held, state.Stale)
		if a.Runtime.Away != "" {
			c.Reason += " away=" + a.Runtime.Away
		}
		if c.Queued >= 2 {
			c.Reason += " queue_full=true"
		}
		if f.Access != "" {
			c.Reason += fmt.Sprintf(" access=%s fits=%t", pickValue(c.Access), c.AccessFit)
		}
		if f.Model != "" {
			c.Reason += fmt.Sprintf(" model=%s fits=%t", pickValue(c.Model), c.ModelFit)
		}
		if f.Skill != "" {
			c.Reason += " skill=" + f.Skill
		}
		if c.Stats.SuccessRate != nil {
			c.Reason += fmt.Sprintf(" success=%.0f%%", 100**c.Stats.SuccessRate)
		}
		if d := c.Stats.ReceiptToReply.MedianSeconds; d != nil {
			c.Reason += fmt.Sprintf(" median=%.0fs", *d)
		}
		out.Candidates = append(out.Candidates, c)
	}
	sort.Slice(out.Candidates, func(i, j int) bool {
		a, b := out.Candidates[i], out.Candidates[j]
		// Available first, then by quota, access, model (skill is a filter),
		// then how idle (the score).
		if a.Available != b.Available {
			return a.Available
		}
		if qa, qb := pickQuotaRank(a.Quota), pickQuotaRank(b.Quota); qa != qb {
			return qa < qb
		}
		if a.AccessFit != b.AccessFit {
			return a.AccessFit
		}
		if a.ModelFit != b.ModelFit {
			return a.ModelFit
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Name < b.Name
	})
	if f.Count > 0 && len(out.Candidates) > f.Count {
		out.Candidates = out.Candidates[:f.Count]
	}
	return out
}

func pickValue(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
