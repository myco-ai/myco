package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func projectWakeDenied(message string) error {
	return domain.Errf(domain.CodePermissionDenied, "%s", message).WithSuggestion("use --project with an active project you coordinate and an ordinary agent member owned by its owner; otherwise ask the owner to schedule it")
}

// Re-read all identities: names alone cannot authorize an approved or stored wake
// after an agent or project is removed and recreated under the same name.
func (s *WakeService) projectWakeScope(ctx context.Context, coordinator *domain.Agent, target *domain.Agent, project, projectID, owner string) (*ProjectView, *domain.Agent, error) {
	if s.projects == nil || project == "" {
		return nil, nil, projectWakeDenied("scheduling another agent requires a project")
	}
	fresh, err := s.agents.Get(ctx, coordinator.Name)
	if domain.IsCode(err, domain.CodeNotFound) || err == nil && fresh.ID != coordinator.ID {
		return nil, nil, projectWakeDenied("coordinator identity changed")
	}
	if err != nil {
		return nil, nil, err
	}
	p, err := s.projects.load(ctx, project)
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil, nil, projectWakeDenied("project no longer exists")
	}
	if err != nil {
		return nil, nil, err
	}
	if p.Project.Archived || !p.coordinates(fresh) {
		return nil, nil, projectWakeDenied("caller no longer coordinates this active project")
	}
	if projectID != "" && p.Project.ID != projectID || owner != "" && p.Project.Owner != owner {
		return nil, nil, projectWakeDenied("project identity or owner changed")
	}
	if target.Kind() != domain.KindAgent || p.member(target.Name) == nil || target.Owner != p.Project.Owner || target.Owner == "" {
		return nil, nil, projectWakeDenied("target must be an ordinary project agent owned by the project owner")
	}
	m, err := s.members.Get(ctx, p.Project.Owner)
	if domain.IsCode(err, domain.CodeNotFound) || err == nil && !m.Active() {
		return nil, nil, projectWakeDenied("project owner is inactive")
	}
	if err != nil {
		return nil, nil, err
	}
	return p, fresh, nil
}

func (s *WakeService) createProjectLocked(ctx context.Context, by *domain.Agent, target string, in WakeInput, dry bool, approved string, pinned *wakeIntent) (*WakeChange, error) {
	if in.Command != "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "conditions run commands; only the agent itself or its owner may add them").WithSuggestion("use --in, --at or --cron for another project member")
	}
	a, err := s.agents.Get(ctx, domain.AgentName(target))
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil, projectWakeDenied("target is not a project agent")
	}
	if err != nil {
		return nil, err
	}
	projectID, owner := "", ""
	if pinned != nil {
		if pinned.AgentID != a.ID || pinned.CoordinatorID != by.ID {
			return nil, projectWakeDenied("wake identities changed; request approval again")
		}
		projectID, owner = pinned.ProjectID, pinned.Owner
	}
	p, coordinator, err := s.projectWakeScope(ctx, by, a, in.Project, projectID, owner)
	if err != nil {
		return nil, err
	}
	policy, err := s.policy(ctx, a)
	if err != nil {
		return nil, err
	}
	if policy == "off" {
		return nil, domain.Errf(domain.CodePermissionDenied, "wakeups are disabled by this agent's owner").WithSuggestion("ask the target's owner to enable wakeups in its agent settings")
	}
	w, err := s.prepare(ctx, a, in)
	if err != nil {
		return nil, err
	}
	w.From, w.CreatedBy = a.Name, string(coordinator.Name)
	w.Inputs["wake_coordinator_id"], w.Inputs["wake_project_id"] = coordinator.ID, p.Project.ID
	if dry {
		return &WakeChange{Status: "dry_run", Automation: &AutomationOut{Automation: w}}, nil
	}
	if approved == "" && (policy != "allow" || !p.Project.CoordinatorAutomations) {
		owner, err := s.members.Get(ctx, p.Project.Owner)
		if err != nil {
			return nil, err
		}
		payload, _ := json.Marshal(wakeIntent{AgentID: a.ID, Owner: a.Owner, Input: in, Target: string(a.Name), CoordinatorID: coordinator.ID, ProjectID: p.Project.ID})
		title := fmt.Sprintf("%s schedules a wakeup for %s in %s", coordinator.Name, a.Name, p.Project.Name)
		apr, err := s.approvals.AskTyped(ctx, owner, coordinator.Name, WakeApprovalKind, title, wakeApprovalDescription(in), string(payload))
		if err != nil {
			return nil, err
		}
		return &WakeChange{Status: "pending", ApprovalID: apr.ID}, nil
	}
	// Claim only after the pinned scope, policy, schedule and limits still pass.
	if approved != "" {
		if err := s.approvals.approvals.Claim(ctx, approved); err != nil {
			return nil, err
		}
	}
	w.ID, w.ApprovedBy = s.autos.ids.New("wak"), approved
	if err := s.autos.repo.Create(ctx, w); err != nil {
		return nil, err
	}
	return &WakeChange{Status: "applied", Automation: &AutomationOut{Automation: w}}, nil
}

func (s *WakeService) projectWakeCoordinator(ctx context.Context, w *domain.Automation, a *domain.Agent) (*domain.Agent, *ProjectView, error) {
	coordinator, err := s.agents.Get(ctx, domain.AgentName(w.CreatedBy))
	if domain.IsCode(err, domain.CodeNotFound) || err == nil && coordinator.ID != w.Inputs["wake_coordinator_id"] {
		return nil, nil, projectWakeDenied("coordinator identity changed")
	}
	if err != nil {
		return nil, nil, err
	}
	p, fresh, err := s.projectWakeScope(ctx, coordinator, a, w.Project, w.Inputs["wake_project_id"], w.OwnerID)
	return fresh, p, err
}

func (s *WakeService) pauseProjectWakeLocked(ctx context.Context, w *domain.Automation, r *domain.AutomationRun, reason string) (*domain.AutomationRun, error) {
	w.Enabled, w.DisabledReason, w.NextRunAt = false, reason, time.Time{}
	w.SkippedCount++
	w.LastSkipReason = reason
	r.Outcome, r.Error = domain.RunSkipped, "skipped: "+reason
	if err := s.autos.repo.Save(ctx, w); err != nil {
		return nil, err
	}
	return r, s.autos.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
}
