package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type projectWakeRig struct {
	t                              *testing.T
	ctx                            context.Context
	clock                          *fakeClock
	agents                         *sqlite.AgentRepo
	members                        *sqlite.MemberRepo
	projects                       *sqlite.ProjectRepo
	approvals                      *sqlite.ApprovalRepo
	settings                       *sqlite.SettingRepo
	repo                           *sqlite.AutomationRepo
	messages                       *sqlite.MessageRepo
	wakes                          *app.WakeService
	autos                          *app.AutomationService
	coord, worker, second, outside *domain.Agent
	owner                          *domain.Member
	project                        *domain.Project
}

func newProjectWakeRig(t *testing.T) *projectWakeRig {
	t.Helper()
	r := &projectWakeRig{t: t, ctx: context.Background(), clock: &fakeClock{t: time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)}}
	db, e := sqlite.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	r.agents, r.members, r.projects = sqlite.NewAgentRepo(db), sqlite.NewMemberRepo(db), sqlite.NewProjectRepo(db)
	r.approvals, r.settings, r.repo, r.messages = sqlite.NewApprovalRepo(db), sqlite.NewSettingRepo(db), sqlite.NewAutomationRepo(db), sqlite.NewMessageRepo(db)
	r.owner = &domain.Member{ID: "owner-id", Name: "owner", Role: domain.RoleMember, CreatedAt: r.clock.t}
	r.must(r.members.Create(r.ctx, r.owner))
	r.must(r.members.Create(r.ctx, &domain.Member{ID: "other-id", Name: "other", Role: domain.RoleMember, CreatedAt: r.clock.t}))
	reg := app.NewAgentService(r.agents, security.Tokens{}, security.IDs{}, r.clock, time.Minute, nil)
	for _, name := range []string{"coord", "worker", "second", "outside"} {
		got, err := reg.Register(r.ctx, app.RegisterInput{Name: name, Binding: domain.Binding{Harness: "inbox", SessionID: name}})
		r.must(err)
		got.Agent.Owner = r.owner.ID
		r.must(r.agents.Save(r.ctx, got.Agent))
		switch name {
		case "coord":
			r.coord = got.Agent
		case "worker":
			r.worker = got.Agent
		case "second":
			r.second = got.Agent
		case "outside":
			r.outside = got.Agent
		}
	}
	// A coordinator need not belong to the project's owner. Only the target must.
	r.coord.Owner = "other-id"
	r.must(r.agents.Save(r.ctx, r.coord))
	r.project = &domain.Project{ID: "project-id", Name: "team", Owner: r.owner.ID, Visibility: domain.ProjectMembers, CoordinatorAutomations: true, CreatedAt: r.clock.t, UpdatedAt: r.clock.t}
	r.must(r.projects.Create(r.ctx, r.project))
	r.role(r.coord, domain.ProjectRoleCoordinator)
	r.role(r.second, domain.ProjectRoleCoordinator)
	r.role(r.worker, domain.ProjectRoleMember)
	msgs := app.NewMessageService(r.agents, r.messages, notify.NewMemory(), security.IDs{}, r.clock, app.DefaultMessagePolicy())
	msgs.SetProjects(r.projects)
	r.autos = app.NewAutomationService(r.repo, msgs, r.messages, security.Tokens{}, security.IDs{}, r.clock, slog.New(slog.NewTextHandler(io.Discard, nil)))
	approval := app.NewSuperagentService(nil, r.approvals, r.agents, r.members, msgs, nil, security.IDs{}, r.clock)
	r.wakes = app.NewWakeService(r.autos, r.agents, r.settings, r.members, approval, app.NewProjectService(r.projects, r.agents, security.IDs{}, r.clock), nil, app.NewEventBus())
	return r
}
func (r *projectWakeRig) must(e error) {
	r.t.Helper()
	if e != nil {
		r.t.Fatal(e)
	}
}
func (r *projectWakeRig) role(a *domain.Agent, role domain.ProjectRole) {
	r.t.Helper()
	r.must(r.projects.PutMember(r.ctx, &domain.ProjectMember{Project: r.project.ID, Agent: a.Name, Role: role, AddedAt: r.clock.t}))
}
func (r *projectWakeRig) input() app.WakeInput {
	return app.WakeInput{Project: "team", Name: "Review", Note: "Review the work handed out", InSec: 60, Busy: "queue"}
}
func (r *projectWakeRig) add() *domain.Automation {
	r.t.Helper()
	out, e := r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", r.input(), false)
	r.must(e)
	if out.Status != "applied" {
		r.t.Fatalf("add: %+v", out)
	}
	return out.Automation.Automation
}
func (r *projectWakeRig) policy(v string) {
	r.must(r.settings.Set(r.ctx, "wake-policy:"+r.worker.ID, v))
}

func TestWakeCoordinatorCreatePermissions(t *testing.T) {
	for _, name := range []string{"non-coordinator", "no project", "non-member", "other owner", "archived", "inactive owner", "policy off", "command", "ordinary target"} {
		t.Run(name, func(t *testing.T) {
			r := newProjectWakeRig(t)
			by := r.coord
			target := "worker"
			in := r.input()
			switch name {
			case "non-coordinator":
				by = r.worker
			case "no project":
				in.Project = ""
			case "non-member":
				target = "outside"
			case "other owner":
				r.worker.Owner = "other-id"
				r.must(r.agents.Save(r.ctx, r.worker))
			case "archived":
				r.project.Archived = true
				r.must(r.projects.Save(r.ctx, r.project))
			case "inactive owner":
				r.owner.RemovedAt = r.clock.t
				r.must(r.members.Save(r.ctx, r.owner))
			case "policy off":
				r.policy("off")
			case "command":
				in.InSec = 0
				in.Command = "echo ready"
			case "ordinary target":
				r.worker.Binding.Harness = "machine"
				r.must(r.agents.Save(r.ctx, r.worker))
			}
			// Keep the non-coordinator call cross-agent, rather than testing self scheduling.
			if name == "non-coordinator" {
				target = "second"
			}
			_, e := r.wakes.Create(r.ctx, app.Actor{Agent: by}, target, in, false)
			if !domain.IsCode(e, domain.CodePermissionDenied) {
				t.Fatalf("permission: %v", e)
			}
			all, e := r.repo.List(r.ctx)
			r.must(e)
			if len(all) != 0 {
				t.Fatal("denied request saved")
			}
		})
	}
	r := newProjectWakeRig(t)
	preview, e := r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", r.input(), true)
	r.must(e)
	if preview.Status != "dry_run" {
		t.Fatalf("dry run: %+v", preview)
	}
	all, e := r.repo.List(r.ctx)
	r.must(e)
	if len(all) != 0 {
		t.Fatal("dry run saved")
	}
	w := r.add()
	if w.From != "worker" || w.To != "worker" || w.OwnerID != r.owner.ID || w.Inputs["wake_coordinator_id"] != r.coord.ID || w.Inputs["wake_project_id"] != r.project.ID {
		t.Fatalf("identity: %+v", w)
	}
}

func TestWakeCoordinatorApprovalPinsScope(t *testing.T) {
	for _, policy := range []string{"allow", "ask"} {
		t.Run(policy, func(t *testing.T) {
			r := newProjectWakeRig(t)
			r.policy(policy)
			r.project.CoordinatorAutomations = policy == "ask"
			r.must(r.projects.Save(r.ctx, r.project))
			out, e := r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", r.input(), false)
			r.must(e)
			if out.Status != "pending" || out.Automation != nil {
				t.Fatalf("pending: %+v", out)
			}
			all, e := r.repo.List(r.ctx)
			r.must(e)
			if len(all) != 0 {
				t.Fatal("pending applied")
			}
			apr, e := r.approvals.Get(r.ctx, out.ApprovalID)
			r.must(e)
			var intent struct {
				AgentID, Owner, CoordinatorID, ProjectID string
				Input                                    app.WakeInput
			}
			// JSON field names are the public wake approval contract, not Go field names.
			var payload map[string]json.RawMessage
			r.must(json.Unmarshal([]byte(apr.Payload), &payload))
			for key, want := range map[string]string{"agent_id": r.worker.ID, "owner": r.owner.ID, "coordinator_id": r.coord.ID, "project_id": r.project.ID, "target": "worker"} {
				var got string
				r.must(json.Unmarshal(payload[key], &got))
				if got != want {
					t.Fatalf("%s: %s", key, got)
				}
			}
			r.must(json.Unmarshal(payload["input"], &intent.Input))
			if intent.Input != r.input() {
				t.Fatal("approval input changed")
			}
			if apr.Agent != r.coord.Name || apr.Owner != r.owner.ID || !strings.Contains(apr.What, "coord schedules a wakeup for worker in team") {
				t.Fatalf("approval: %+v", apr)
			}
			other, e := r.members.Get(r.ctx, "other-id")
			r.must(e)
			if _, e = r.wakes.Approve(r.ctx, apr, other, nil); !domain.IsCode(e, domain.CodePermissionDenied) {
				t.Fatalf("wrong approver: %v", e)
			}
			// Relative delays start when the owner approves, as for self wakeups.
			r.clock.t = r.clock.t.Add(10 * time.Minute)
			_, e = r.wakes.Approve(r.ctx, apr, r.owner, nil)
			r.must(e)
			all, e = r.repo.List(r.ctx)
			r.must(e)
			if len(all) != 1 || all[0].ApprovedBy != apr.ID || !all[0].StartsAt.Equal(r.clock.t.Add(time.Minute)) {
				t.Fatalf("applied: %+v", all)
			}
			if _, e = r.wakes.Approve(r.ctx, apr, r.owner, nil); e == nil {
				t.Fatal("approval replayed")
			}
		})
	}
	for _, change := range []string{"demoted", "target identity", "project identity", "owner", "off", "inactive owner"} {
		t.Run(change, func(t *testing.T) {
			r := newProjectWakeRig(t)
			r.project.CoordinatorAutomations = false
			r.must(r.projects.Save(r.ctx, r.project))
			out, e := r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", r.input(), false)
			r.must(e)
			apr, e := r.approvals.Get(r.ctx, out.ApprovalID)
			r.must(e)
			switch change {
			case "demoted":
				r.role(r.coord, domain.ProjectRoleMember)
			case "target identity":
				r.must(r.agents.Delete(r.ctx, r.worker.Name))
				r.worker.ID = "replacement"
				r.must(r.agents.Create(r.ctx, r.worker))
			case "project identity":
				r.must(r.projects.Delete(r.ctx, r.project.ID))
				r.project.ID = "replacement"
				r.must(r.projects.Create(r.ctx, r.project))
				r.role(r.coord, domain.ProjectRoleCoordinator)
				r.role(r.worker, domain.ProjectRoleMember)
			case "owner":
				r.project.Owner = "other-id"
				r.must(r.projects.Save(r.ctx, r.project))
			case "off":
				r.policy("off")
			case "inactive owner":
				r.owner.RemovedAt = r.clock.t
				r.must(r.members.Save(r.ctx, r.owner))
			}
			if _, e = r.wakes.Approve(r.ctx, apr, r.owner, nil); !domain.IsCode(e, domain.CodePermissionDenied) {
				t.Fatalf("approval scope: %v", e)
			}
			all, e := r.repo.List(r.ctx)
			r.must(e)
			if len(all) != 0 {
				t.Fatal("stale approval applied")
			}
		})
	}
}

func TestWakeCoordinatorDeliveryAndMemberLimits(t *testing.T) {
	r := newProjectWakeRig(t)
	w := r.add()
	r.clock.t = r.clock.t.Add(time.Minute)
	r.autos.RunDue(r.ctx)
	rs, e := r.repo.Runs(r.ctx, w.ID, 1)
	r.must(e)
	if len(rs) != 1 || rs[0].Outcome != domain.RunSent {
		t.Fatalf("fire: %+v", rs)
	}
	m, e := r.messages.Get(r.ctx, rs[0].MessageID)
	r.must(e)
	if m.From != "worker" || m.To != "worker" || m.Project != "team" || !strings.Contains(m.Body, "Set up for you by coordinator coord (project team)") || strings.Contains(m.Body, "your own earlier note") || strings.Contains(m.Body, "Scheduled by itself") {
		t.Fatalf("delivery: %+v", m)
	}
	raw, e := r.settings.Get(r.ctx, "wake-daily:"+r.worker.ID)
	r.must(e)
	if !strings.Contains(raw, `"count":1`) {
		t.Fatal(raw)
	}
	// Self and coordinator wakes share the target's enabled limit.
	for i := 0; i < app.MaxEnabledWakes; i++ {
		_, e = r.wakes.Create(r.ctx, app.Actor{Agent: r.worker}, "", app.WakeInput{InSec: 120, Note: fmt.Sprint(i)}, false)
		r.must(e)
	}
	if _, e = r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", r.input(), false); !domain.IsCode(e, domain.CodeRateLimited) {
		t.Fatalf("member limit: %v", e)
	}
}

func TestWakeCoordinatorScopeLostPausesAtFire(t *testing.T) {
	for _, change := range []string{"demoted", "member left", "archived", "owner changed", "owner inactive", "off", "coordinator identity"} {
		t.Run(change, func(t *testing.T) {
			r := newProjectWakeRig(t)
			w := r.add()
			switch change {
			case "demoted":
				r.role(r.coord, domain.ProjectRoleMember)
			case "member left":
				r.must(r.projects.DeleteMember(r.ctx, r.project.ID, r.worker.Name))
			case "archived":
				r.project.Archived = true
				r.must(r.projects.Save(r.ctx, r.project))
			case "owner changed":
				r.worker.Owner = "other-id"
				r.must(r.agents.Save(r.ctx, r.worker))
			case "owner inactive":
				r.owner.RemovedAt = r.clock.t
				r.must(r.members.Save(r.ctx, r.owner))
			case "off":
				r.policy("off")
			case "coordinator identity":
				r.must(r.agents.Delete(r.ctx, r.coord.Name))
				r.coord.ID = "replacement"
				r.must(r.agents.Create(r.ctx, r.coord))
			}
			r.clock.t = r.clock.t.Add(time.Minute)
			r.autos.RunDue(r.ctx)
			saved, e := r.repo.Get(r.ctx, w.ID)
			r.must(e)
			rs, e := r.repo.Runs(r.ctx, w.ID, 1)
			r.must(e)
			if saved.Enabled || saved.LastSkipReason == "" || !saved.NextRunAt.IsZero() || len(rs) != 1 || rs[0].Outcome != domain.RunSkipped || rs[0].MessageID != "" {
				t.Fatalf("stale wake: %+v %+v", saved, rs)
			}
		})
	}
}

func TestWakeCoordinatorChangeRights(t *testing.T) {
	for _, actor := range []string{"creator", "other coordinator", "recipient", "owner", "outsider"} {
		for _, action := range []string{"pause", "resume", "run", "remove"} {
			t.Run(actor+"/"+action, func(t *testing.T) {
				r := newProjectWakeRig(t)
				w := r.add()
				by := app.Actor{Agent: r.coord}
				switch actor {
				case "other coordinator":
					by.Agent = r.second
				case "recipient":
					by.Agent = r.worker
				case "owner":
					by = app.Actor{Member: r.owner}
				case "outsider":
					by.Agent = r.outside
				}
				_, e := r.wakes.Change(r.ctx, by, w.ID, action, false)
				allowed := actor == "creator" && action != "run" || actor == "owner" || actor == "other coordinator" && action == "pause" || actor == "recipient"
				if allowed && e != nil || !allowed && e == nil {
					t.Fatalf("allowed=%v: %v", allowed, e)
				}
			})
		}
	}
	r := newProjectWakeRig(t)
	w := r.add()
	r.role(r.coord, domain.ProjectRoleMember)
	for _, action := range []string{"resume", "run"} {
		if _, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.coord}, w.ID, action, false); !domain.IsCode(e, domain.CodePermissionDenied) {
			t.Fatalf("demoted %s: %v", action, e)
		}
	}
	_, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.coord}, w.ID, "pause", false)
	r.must(e)
	_, e = r.wakes.Change(r.ctx, app.Actor{Agent: r.coord}, w.ID, "remove", false)
	r.must(e)
}

func TestWakeCoordinatorSharesRecipientDailyCap(t *testing.T) {
	r := newProjectWakeRig(t)
	in := r.input()
	in.InSec = 0
	in.Cron = "*/30 * * * *"
	added, e := r.wakes.Create(r.ctx, app.Actor{Agent: r.coord}, "worker", in, false)
	r.must(e)
	r.must(r.settings.Set(r.ctx, "wake-daily:"+r.worker.ID, fmt.Sprintf(`{"day":%q,"count":48}`, r.clock.t.Format("2006-01-02"))))
	fired, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, added.Automation.Automation.ID, "run", false)
	r.must(e)
	if fired.Run.Outcome != domain.RunSkipped || fired.Run.Error != "skipped: daily limit" {
		t.Fatalf("cap: %+v", fired.Run)
	}
	counter, e := r.settings.Get(r.ctx, "wake-daily:"+r.coord.ID)
	r.must(e)
	if counter != "" {
		t.Fatal("charged coordinator instead of recipient")
	}
}

func TestWakeCoordinatorDeliversAsMembersOwnWake(t *testing.T) {
	for _, restriction := range []string{"allow-from", "private"} {
		t.Run(restriction, func(t *testing.T) {
			r := newProjectWakeRig(t)
			if restriction == "allow-from" {
				r.worker.AllowFrom = []domain.AgentName{"outside"}
			} else {
				r.worker.Visibility = domain.VisibilityPrivate
			}
			r.must(r.agents.Save(r.ctx, r.worker))
			w := r.add()
			fired, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, w.ID, "run", false)
			r.must(e)
			if fired.Run.Outcome != domain.RunSent || fired.Run.MessageID == "" {
				t.Fatalf("member's self wake not delivered: %+v", fired.Run)
			}
			message, err := r.messages.Get(r.ctx, fired.Run.MessageID)
			r.must(err)
			if message.From != r.worker.Name || message.To != r.worker.Name {
				t.Fatalf("not self-sent: %+v", message)
			}
		})
	}
}

func TestWakeCoordinatorChangesRecheckSchedulingPermission(t *testing.T) {
	for _, change := range []string{"project permission", "ask policy", "off policy"} {
		t.Run(change, func(t *testing.T) {
			r := newProjectWakeRig(t)
			w := r.add()
			switch change {
			case "project permission":
				r.project.CoordinatorAutomations = false
				r.must(r.projects.Save(r.ctx, r.project))
			case "ask policy":
				r.policy("ask")
			case "off policy":
				r.policy("off")
			}
			for _, action := range []string{"resume", "run"} {
				if _, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.coord}, w.ID, action, false); !domain.IsCode(e, domain.CodePermissionDenied) {
					t.Fatalf("%s: %v", action, e)
				}
			}
		})
	}
}

func TestWakeCoordinatorOwnerAndAdminKeepChangeAuthority(t *testing.T) {
	for _, who := range []string{"owner", "admin"} {
		for _, policy := range []string{"allow", "ask", "off"} {
			t.Run(who+"/"+policy, func(t *testing.T) {
				r := newProjectWakeRig(t)
				w := r.add()
				r.project.CoordinatorAutomations = false
				r.must(r.projects.Save(r.ctx, r.project))
				r.policy(policy)
				by := app.Actor{Member: r.owner}
				if who == "admin" {
					by = app.Actor{Admin: true}
				}
				for _, action := range []string{"resume", "run"} {
					result, e := r.wakes.Change(r.ctx, by, w.ID, action, false)
					if policy == "off" {
						if !domain.IsCode(e, domain.CodePermissionDenied) {
							t.Fatalf("off %s: %v", action, e)
						}
						continue
					}
					r.must(e)
					if action == "run" && (result.Run == nil || result.Run.Outcome != domain.RunSent) {
						t.Fatalf("owner-authorized run: %+v", result)
					}
				}
			})
		}
	}
}

func TestWakeCoordinatorSetupMemberKeepsSelfControls(t *testing.T) {
	r := newProjectWakeRig(t)
	w := r.add()
	r.project.CoordinatorAutomations = false
	r.must(r.projects.Save(r.ctx, r.project))
	for _, action := range []string{"pause", "resume", "run", "remove"} {
		out, e := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, w.ID, action, false)
		r.must(e)
		if action == "run" && (out.Run == nil || out.Run.Outcome != domain.RunSent) {
			t.Fatalf("member run: %+v", out)
		}
	}
}
func TestWakeCoordinatorSetupLegacySenderStillSelfDelivers(t *testing.T) {
	r := newProjectWakeRig(t)
	w := r.add()
	w.From = r.coord.Name
	r.must(r.repo.Save(r.ctx, w))
	r.clock.t = r.clock.t.Add(time.Minute)
	r.autos.RunDue(r.ctx)
	runs, e := r.repo.Runs(r.ctx, w.ID, 1)
	r.must(e)
	if len(runs) != 1 || runs[0].Outcome != domain.RunSent {
		t.Fatalf("legacy record: %+v", runs)
	}
	saved, e := r.repo.Get(r.ctx, w.ID)
	r.must(e)
	if saved.From != r.worker.Name {
		t.Fatalf("legacy sender not normalized: %+v", saved)
	}
	m, e := r.messages.Get(r.ctx, runs[0].MessageID)
	r.must(e)
	if m.From != r.worker.Name || m.To != r.worker.Name {
		t.Fatalf("legacy not self-sent: %+v", m)
	}
}
