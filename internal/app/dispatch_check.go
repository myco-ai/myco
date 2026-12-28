package app

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// HomeLabel is the label an agent's owner sets to say which project it
// works for when it is a member of several: home_project=<project name>.
const HomeLabel = "home_project"

// QuotaStaleAfter is how old an agent's quota may be before a coordinator's
// task to it is checked against members with fresher numbers.
const QuotaStaleAfter = time.Hour

// HomeProject is the project an agent works for: the project its
// home_project=<name> label names (when it is a member of it), else its
// only project. "" when it is in none, or in several without the label.
func HomeProject(labels []string, projects []string) string {
	for _, l := range labels {
		k, v, ok := strings.Cut(l, "=")
		if ok && strings.TrimSpace(k) == HomeLabel {
			v = strings.TrimSpace(v)
			for _, p := range projects {
				if strings.EqualFold(p, v) {
					return p
				}
			}
		}
	}
	if len(projects) == 1 {
		return projects[0]
	}
	return ""
}

// IsExternal reports whether a member with these projects and home works
// for none of the context projects (the project a roster or pick is for,
// or the calling agent's own projects). No context: nobody is external.
// A known home decides; otherwise any shared project makes it internal.
func IsExternal(home string, projects, context []string) bool {
	if len(context) == 0 {
		return false
	}
	if home != "" {
		return !slices.Contains(context, home)
	}
	for _, p := range projects {
		if slices.Contains(context, p) {
			return false
		}
	}
	return true
}

// SkillTags are an agent's skills, capabilities and labels, lower case,
// without key=value labels other than skill=<x>.
func SkillTags(a *domain.Agent) []string {
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, c := range a.Capabilities {
		add(c)
	}
	for _, s := range a.Skills {
		add(s.Name)
	}
	for _, l := range a.Labels {
		if k, v, ok := strings.Cut(l, "="); ok {
			if k == "skill" || k == "skills" {
				add(v)
			}
			continue
		}
		add(l)
	}
	sort.Strings(out)
	return out
}

func sharedTags(a, b []string) []string {
	var out []string
	for _, t := range a {
		if slices.Contains(b, t) {
			out = append(out, t)
		}
	}
	return out
}

// DispatchMember is one agent as the dispatch check sees it.
type DispatchMember struct {
	Agent *domain.Agent
	State AgentOverview
	// Quota is its availability (available, blocked, unknown) as the
	// sender may see it; QuotaVisible false when the sender may not read
	// its account (the quota then decides nothing); QuotaAge how old its
	// numbers are, nil when it never reported any.
	Quota        string
	QuotaVisible bool
	QuotaAge     *time.Duration
	Projects     []string
	Home         string
}

func (m DispatchMember) load() int { return m.State.Queued + m.State.InProgress }
func (m DispatchMember) cli() string {
	if m.Agent.Runtime.CLI != "" {
		return m.Agent.Runtime.CLI
	}
	return m.Agent.Binding.Harness
}

// DispatchInput is a coordinator's task to check.
type DispatchInput struct {
	Sender  *domain.Agent
	Project string
	Target  DispatchMember
	// TargetMember: the target is a member of Project. TargetProjects are
	// its projects the sender can see.
	TargetMember   bool
	TargetProjects []string
	// Members are Project's other members (the target and sender are
	// skipped if present).
	Members []DispatchMember
	// TaskID is the task this one serves (the sender's current task), for
	// the fork suggestion; "" uses $MYCO_MESSAGE_ID.
	TaskID string
}

// CheckDispatch applies the coordinator dispatch rules (docs/task-board.md,
// "Dispatch checks"): nil lets the task through. Only AI agents are
// checked; people, shell and machine nodes are not.
func CheckDispatch(in DispatchInput) *api.DispatchCheck {
	t := in.Target
	if t.Agent == nil || t.Agent.Kind() != domain.KindAgent {
		return nil
	}
	out := &api.DispatchCheck{Target: string(t.Agent.Name), Project: in.Project, Reasons: []string{}, Candidates: []api.DispatchCandidate{}}
	tags := SkillTags(t.Agent)
	// 1. It must work for the project.
	if !in.TargetMember {
		out.Reasons = append(out.Reasons, "not_member")
	} else if t.Home != "" && t.Home != in.Project {
		out.Reasons = append(out.Reasons, "home="+t.Home)
	}
	if len(out.Reasons) > 0 {
		out.Check = api.DispatchWrongProject
		out.TargetProjects = in.TargetProjects
		out.Candidates = candidates(in, tags, usable)
		out.NextSteps = nextSteps(in, out, tags)
		return out
	}
	// 2. It must be there to take it.
	if !t.State.Online {
		out.Reasons = append(out.Reasons, "offline")
	}
	if t.Agent.Runtime.Away != "" {
		out.Reasons = append(out.Reasons, "away="+t.Agent.Runtime.Away)
	}
	if t.QuotaVisible && t.Quota == "blocked" {
		out.Reasons = append(out.Reasons, "quota_blocked")
	}
	if len(out.Reasons) > 0 {
		out.Check = api.DispatchTargetUnavailable
		out.Candidates = candidates(in, tags, usable)
		out.NextSteps = nextSteps(in, out, tags)
		return out
	}
	// 3. Unknown or old quota is not full quota: hold it back only when a
	// member with the same skills has known quota and room.
	if t.QuotaVisible && t.Quota != "available" {
		reason := ""
		switch {
		case t.QuotaAge == nil:
			reason = "quota_unknown"
		case *t.QuotaAge > QuotaStaleAfter:
			reason = "quota_stale"
		}
		if reason != "" {
			c := candidates(in, tags, func(m DispatchMember) bool { return usable(m) && m.Quota == "available" })
			if len(c) > 0 {
				out.Check = api.DispatchTargetUnavailable
				out.Reasons = append(out.Reasons, reason)
				out.Candidates = c
				out.NextSteps = nextSteps(in, out, tags)
				return out
			}
		}
	}
	// 4. Two or more tasks queued or at work, while a member with the same
	// skills is idle.
	if t.load() >= 2 {
		c := candidates(in, tags, func(m DispatchMember) bool { return usable(m) && m.load() == 0 })
		if len(c) > 0 {
			out.Check = api.DispatchOverloaded
			out.Reasons = append(out.Reasons, fmt.Sprintf("queue=%d", t.load()))
			out.Candidates = c
			out.NextSteps = nextSteps(in, out, tags)
			return out
		}
	}
	return nil
}

// usable: online, not away, quota not used up, queue not full.
func usable(m DispatchMember) bool {
	return m.State.Online && m.Agent.Runtime.Away == "" && !(m.QuotaVisible && m.Quota == "blocked") && m.load() < 2
}

// candidates are the project's other AI members that share the target's
// skills (any member when the target has none), accept the sender's
// tasks, work for the project and pass ok; best first, at most 3.
func candidates(in DispatchInput, tags []string, ok func(DispatchMember) bool) []api.DispatchCandidate {
	type cand struct {
		m      DispatchMember
		shared []string
	}
	var list []cand
	for _, m := range in.Members {
		a := m.Agent
		if a == nil || a.Kind() != domain.KindAgent || a.Name == in.Target.Agent.Name || (in.Sender != nil && a.Name == in.Sender.Name) {
			continue
		}
		if m.Home != "" && m.Home != in.Project {
			continue
		}
		if in.Sender != nil && (!domain.MaySendTo(in.Sender, a) || !a.Accepts(in.Sender.Name)) {
			continue
		}
		shared := sharedTags(tags, SkillTags(a))
		if len(tags) > 0 && len(shared) == 0 {
			continue
		}
		if !ok(m) {
			continue
		}
		list = append(list, cand{m, shared})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].m, list[j].m
		if qa, qb := pickQuotaRank(a.Quota), pickQuotaRank(b.Quota); qa != qb {
			return qa < qb
		}
		if a.load() != b.load() {
			return a.load() < b.load()
		}
		if len(list[i].shared) != len(list[j].shared) {
			return len(list[i].shared) > len(list[j].shared)
		}
		return a.Agent.Name < b.Agent.Name
	})
	out := []api.DispatchCandidate{}
	for _, c := range list {
		if len(out) == 3 {
			break
		}
		d := api.DispatchCandidate{Name: string(c.m.Agent.Name), Queued: c.m.State.Queued, InProgress: c.m.State.InProgress,
			Quota: c.m.Quota, Model: c.m.Agent.Runtime.Model, CLI: c.m.cli(), Skills: c.shared}
		if c.m.QuotaAge != nil {
			s := int64(*c.m.QuotaAge / time.Second)
			d.QuotaAgeSeconds = &s
		}
		out = append(out, d)
	}
	return out
}

func nextSteps(in DispatchInput, c *api.DispatchCheck, tags []string) []api.NextStep {
	var out []api.NextStep
	if len(c.Candidates) > 0 {
		to := c.Candidates[0].Name
		out = append(out, api.NextStep{Kind: "send", Command: fmt.Sprintf("myco message send --to %s --project %s --body-file <task>", shellArg(to), shellArg(in.Project)),
			Note: "send the same task to " + to + " instead"})
	} else {
		var forkable []DispatchMember
		for _, m := range in.Members {
			if m.Agent != nil && (m.Home == "" || m.Home == in.Project) {
				forkable = append(forkable, m)
			}
		}
		if in.TargetMember && (in.Target.Home == "" || in.Target.Home == in.Project) {
			forkable = append(forkable, in.Target)
		}
		out = append(out, AddMemberSteps(in.Project, tags, forkable, in.TaskID)...)
	}
	if c.Check == api.DispatchWrongProject && slices.Contains(c.Reasons, "not_member") {
		// The Hub sends project tasks to members only; --force cannot change that.
		out = append(out, api.NextStep{Kind: "add", Command: fmt.Sprintf("myco project add --name %s --agent %s", shellArg(in.Project), shellArg(c.Target)),
			Note: "only if " + c.Target + " should work for " + in.Project + " too (its owner, or a coordinator for its owner's nodes)"})
		return out
	}
	out = append(out, api.NextStep{Kind: "force", Command: fmt.Sprintf("myco message send --to %s --project %s --force --reason '<why>' --body-file <task>", shellArg(c.Target), shellArg(in.Project)),
		Note: "send it to " + c.Target + " anyway; the reason is recorded and counted in myco stats coordinator"})
	return out
}

// AddMemberSteps suggests how to add someone with these skills to project:
// copy a member that has them (Claude Code or Codex on a machine, online,
// quota not used up), and invite a new Claude Code cloud agent.
func AddMemberSteps(project string, skills []string, members []DispatchMember, taskID string) []api.NextStep {
	var out []api.NextStep
	var best *DispatchMember
	for i := range members {
		m := members[i]
		a := m.Agent
		if a == nil || a.Kind() != domain.KindAgent || a.MachineID == "" || a.Binding.SessionID == "" || a.Binding.Workdir == "" {
			continue
		}
		if cli := m.cli(); cli != "claude" && cli != "codex" {
			continue
		}
		if !m.State.Online || a.Runtime.Away != "" || (m.QuotaVisible && m.Quota == "blocked") {
			continue
		}
		if len(skills) > 0 && len(sharedTags(skills, SkillTags(a))) == 0 {
			continue
		}
		if best == nil || pickQuotaRank(m.Quota) < pickQuotaRank(best.Quota) || (pickQuotaRank(m.Quota) == pickQuotaRank(best.Quota) && a.Name < best.Agent.Name) {
			best = &members[i]
		}
	}
	task := "$MYCO_MESSAGE_ID"
	if taskID != "" {
		task = taskID
	}
	if best != nil {
		out = append(out, api.NextStep{Kind: "fork", Command: fmt.Sprintf("myco agent fork --from %s --for-task %s", shellArg(string(best.Agent.Name)), shellArg(task)),
			Note: "copy " + string(best.Agent.Name) + ", which has these skills, on its machine (docs/agent-forks.md)"})
	}
	p := project
	if p == "" {
		p = "<project>"
	}
	what := "worker"
	if len(skills) > 0 {
		what = strings.Join(skills, ", ")
	}
	out = append(out, api.NextStep{Kind: "invite", Command: fmt.Sprintf("myco project invite-agent --name %s --description %s --note %s --wait 10m",
		shellArg(p), shellArg("Claude Code cloud session: "+what), shellArg(what)),
		Note: "then start a new Claude Code cloud session (claude.ai/code) and give it the sentence this prints; it joins the project"})
	return out
}

// shellArg quotes s for a POSIX shell when it needs it.
func shellArg(s string) string {
	if s == "" {
		return "''"
	}
	if strings.HasPrefix(s, "<") || strings.HasPrefix(s, "$") {
		if !strings.ContainsAny(s, " '\"") {
			return s
		}
	}
	safe := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=@+,", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
