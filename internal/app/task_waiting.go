package app

import (
	"context"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

type TaskWaitingService struct {
	repo     domain.TaskWaitingRepository
	projects *ProjectService
	members  domain.MemberRepository
	agents   domain.AgentRepository
	clock    Clock
}

func NewTaskWaitingService(repo domain.TaskWaitingRepository, projects *ProjectService, members domain.MemberRepository, agents domain.AgentRepository, clock Clock) *TaskWaitingService {
	return &TaskWaitingService{repo, projects, members, agents, clock}
}
func (s *TaskWaitingService) List(ctx context.Context, by Actor, project, address string, limit int) (api.TaskWaiting, error) {
	out := api.TaskWaiting{ObservedAt: s.clock.Now(), Items: []api.TaskWaitingItem{}}
	if by.Agent == nil && by.Member == nil {
		return out, domain.Errf(domain.CodeUnauthenticated, "waiting tasks require a member or agent")
	}
	if project == "" {
		return out, domain.Errf(domain.CodeInvalidArgument, "project is required")
	}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 500 {
		return out, domain.Errf(domain.CodeInvalidArgument, "limit must be between 1 and 500")
	}
	p, err := s.projects.Get(ctx, by, project)
	if err != nil {
		return out, err
	}
	out.Project = p.Project.Name
	if address == "" {
		if by.Agent != nil {
			address = string(by.Agent.Name)
		} else {
			address = string(ConsoleSender(by.Member.Name))
		}
	}
	f := domain.TaskWaitingFilter{Project: out.Project, Address: domain.AgentName(address), Now: out.ObservedAt, Limit: limit + 1}
	if IsConsoleSender(domain.AgentName(address)) {
		member, err := s.members.GetByName(ctx, strings.TrimPrefix(address, "@console:"))
		if err != nil {
			return out, err
		}
		if !member.RemovedAt.IsZero() {
			return out, domain.Errf(domain.CodeNotFound, "member not found")
		}
		if !by.Manages() && !((by.Member != nil && by.Member.ID == member.ID) || (by.Agent != nil && by.Agent.Owner == member.ID)) {
			return out, domain.Errf(domain.CodePermissionDenied, "you may only inspect waits addressed to you")
		}
		f.MemberID = member.ID
	} else {
		a, err := s.agents.Get(ctx, domain.AgentName(address))
		if err != nil {
			return out, err
		}
		if !by.Manages() && !((by.Agent != nil && by.Agent.Name == a.Name) || (by.Member != nil && by.Member.ID == a.Owner)) {
			return out, domain.Errf(domain.CodePermissionDenied, "you may only inspect your own agent's waits")
		}
	}
	if by.Agent != nil {
		f.AgentScope = by.Agent.Name
	}
	out.For = address
	rows, err := s.repo.ListWaiting(ctx, f)
	if err != nil {
		return out, err
	}
	out.Truncated = len(rows) > limit
	if out.Truncated {
		rows = rows[:limit]
	}
	for _, r := range rows {
		v := api.TaskWaitingItem{ID: r.Kind + ":" + r.ID, Kind: r.Kind, TaskID: r.TaskID, ThreadID: r.ThreadID, Project: r.Project, From: string(r.From), To: string(r.To), WaitingFor: address, Since: r.Since, Summary: clipRunes(strings.Join(strings.Fields(r.Summary), " "), 240), ApprovalID: r.ApprovalID, SecretID: r.SecretID,
			Agent: api.TaskWaitingAgent{Name: string(r.To), DisplayName: r.DisplayName}}
		if r.Kind == "question" {
			v.QuestionID = r.ID
		}
		if domain.IsSealed(r.Summary) {
			v.Summary = "(encrypted)"
			v.Encrypted = true
		}
		// Task participation does not grant access to another person's native session.
		if by.Manages() || (by.Member != nil && by.Member.ID == r.AgentOwner) || (by.Agent != nil && by.Agent.Name == r.To) {
			v.Agent.MachineID = r.MachineID
			v.Agent.Binding = api.Binding{Harness: r.Binding.Harness, SessionID: r.Binding.SessionID, Environment: r.Binding.Environment, Workdir: r.Binding.Workdir}
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

type approvalTaskContextKey struct{}

// WithApprovalTask carries untrusted task provenance until Ask/AskTyped validate it.
func WithApprovalTask(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, approvalTaskContextKey{}, id)
}
func (s *SuperagentService) approvalTask(ctx context.Context, agent domain.AgentName) (string, error) {
	id, _ := ctx.Value(approvalTaskContextKey{}).(string)
	if id == "" {
		return "", nil
	}
	m, err := s.messages.messages.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if m.Type != domain.TypeTask || m.To != agent || m.Status.Terminal() {
		return "", domain.Errf(domain.CodePermissionDenied, "approval task must be an open task assigned to the requesting agent")
	}
	return id, nil
}
