package app_test

import (
	"context"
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

type projectTaskRig struct {
	ctx              context.Context
	clock            *fakeClock
	projects         *sqlite.ProjectRepo
	agents           *app.AgentService
	messages         *app.MessageService
	automation       *app.AutomationService
	runs             *sqlite.AutomationRepo
	member, outsider *domain.Agent
}

func projectTasks(t *testing.T) *projectTaskRig {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := &projectTaskRig{ctx: context.Background(), clock: &fakeClock{t: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)}, projects: sqlite.NewProjectRepo(db), runs: sqlite.NewAutomationRepo(db)}
	ar, mr, aliases := sqlite.NewAgentRepo(db), sqlite.NewMessageRepo(db), sqlite.NewAliasRepo(db)
	r.agents = app.NewAgentService(ar, security.Tokens{}, security.IDs{}, r.clock, time.Minute, nil)
	r.agents.SetAliases(aliases)
	r.messages = app.NewMessageService(ar, mr, notify.NewMemory(), security.IDs{}, r.clock, app.DefaultMessagePolicy())
	r.messages.SetProjects(r.projects)
	r.messages.SetAliases(aliases)
	for _, n := range []string{"member", "outsider"} {
		out, e := r.agents.Register(r.ctx, app.RegisterInput{Name: n})
		if e != nil {
			t.Fatal(e)
		}
		if n == "member" {
			r.member = out.Agent
		} else {
			r.outsider = out.Agent
		}
	}
	p := &domain.Project{ID: "prj_test", Name: "team", Visibility: "team", CreatedAt: r.clock.t, UpdatedAt: r.clock.t}
	if err := r.projects.Create(r.ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := r.projects.PutMember(r.ctx, &domain.ProjectMember{Project: p.ID, Agent: r.member.Name, Role: domain.ProjectRoleCoordinator, AddedAt: r.clock.t}); err != nil {
		t.Fatal(err)
	}
	r.automation = app.NewAutomationService(r.runs, r.messages, mr, security.Tokens{}, security.IDs{}, r.clock, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

func TestProjectTaskRecipientMembership(t *testing.T) {
	r := projectTasks(t)
	if _, err := r.agents.SetAlias(r.ctx, "other-alias", "outsider", false); err != nil {
		t.Fatal(err)
	}
	root, err := r.messages.Send(r.ctx, r.member, app.SendInput{To: "member", Project: "team", Body: "root"})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"outsider", "other-alias"} {
		for _, thread := range []string{"", root.Message.ThreadID} {
			for _, dry := range []bool{true, false} {
				_, err := r.messages.Send(r.ctx, r.member, app.SendInput{To: target, Project: "team", ThreadID: thread, Body: "new task", DryRun: dry})
				if !domain.IsCode(err, domain.CodePermissionDenied) {
					t.Fatalf("%s thread=%s dry=%t: %v", target, thread, dry, err)
				}
				e := err.(*domain.Error)
				if e.Message != "outsider is not a member of project team" || !strings.Contains(e.Suggestion, "myco project add --name team --agent outsider") {
					t.Fatalf("error: %+v", e)
				}
			}
		}
	}
	if _, err := r.messages.SendFromMember(r.ctx, "owner", "mem_owner", app.SendInput{To: "outsider", Project: "team", Body: "console task", DryRun: true}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("console bypass: %v", err)
	}
	if _, err := r.messages.Send(r.ctx, r.member, app.SendInput{To: "outsider", Project: "team", Type: "note", Body: "a note"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.messages.Send(r.ctx, r.member, app.SendInput{To: "outsider", Body: "outside project"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.messages.Reassign(r.ctx, app.Actor{Admin: true}, root.Message.ID, "other-alias", "", true); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("reassign alias: %v", err)
	}
	allow := []string{"outsider"}
	if _, err := r.agents.UpdateProfile(r.ctx, "outsider", nil, nil, &allow, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.messages.Send(r.ctx, r.member, app.SendInput{To: "outsider", Project: "team", Body: "restricted task", DryRun: true}); err == nil || err.(*domain.Error).Message != "outsider is not a member of project team" {
		t.Fatalf("membership error lost behind allow-from: %v", err)
	}
	if err := r.projects.DeleteMember(r.ctx, "prj_test", "member"); err != nil {
		t.Fatal(err)
	}
	// Removal does not revoke delivery or return paths for tasks already queued.
	got, err := r.messages.Pull(r.ctx, r.member, 10, 0)
	if err != nil || len(got) != 1 || got[0].ID != root.Message.ID {
		t.Fatalf("queued work changed: %v %+v", err, got)
	}
	if _, err := r.messages.Reply(r.ctx, r.member, root.Message.ID, "done", false); err != nil {
		t.Fatal(err)
	}
}

func TestProjectAutomationRecipientMembership(t *testing.T) {
	r := projectTasks(t)
	str := func(s string) *string { return &s }
	caller := app.Caller{Name: "owner", Manages: true}
	input := app.AutomationInput{Name: str("standup"), To: str("outsider"), Project: str("team"), Body: str("report"), Cron: str("0 * * * *"), Once: func() *bool { v := true; return &v }()}
	if _, err := r.automation.Create(r.ctx, caller, input); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("create: %v", err)
	}
	input.Project = nil
	plain, err := r.automation.Create(r.ctx, caller, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.automation.Update(r.ctx, caller, plain.Automation.ID, app.AutomationInput{Project: str("team")}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("project-only update: %v", err)
	}
	if _, err := r.agents.SetAlias(r.ctx, "worker-alias", "member", false); err != nil {
		t.Fatal(err)
	}
	input.Project = str("team")
	input.To = str("worker-alias")
	out, err := r.automation.Create(r.ctx, caller, input)
	if err != nil {
		t.Fatal(err)
	}
	// A removed member skips the due run without consuming a one-shot.
	if err := r.projects.DeleteMember(r.ctx, "prj_test", "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.automation.Update(r.ctx, caller, out.Automation.ID, app.AutomationInput{Name: str("renamed")}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("update recheck: %v", err)
	}
	r.clock.t = out.Automation.NextRunAt
	r.automation.RunDue(r.ctx)
	runs, err := r.runs.Runs(r.ctx, out.Automation.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Outcome != domain.RunSkipped || runs[0].MessageID != "" || !strings.Contains(runs[0].Error, "member is not a member of project team") {
		t.Fatalf("skip: %v %+v", err, runs)
	}
	saved, _ := r.runs.Get(r.ctx, out.Automation.ID)
	if !saved.Enabled || !saved.NextRunAt.After(r.clock.t) {
		t.Fatal("skip consumed once or did not advance schedule")
	}
	if err := r.projects.PutMember(r.ctx, &domain.ProjectMember{Project: "prj_test", Agent: "member", Role: "member", AddedAt: r.clock.t}); err != nil {
		t.Fatal(err)
	}
	// Repointing a saved alias cannot bypass the membership check either.
	if _, err := r.agents.SetAlias(r.ctx, "worker-alias", "outsider", false); err != nil {
		t.Fatal(err)
	}
	run, err := r.automation.RunNow(r.ctx, caller, out.Automation.ID)
	if err != nil || run.Outcome != domain.RunSkipped || !strings.Contains(run.Error, "outsider is not a member") {
		t.Fatalf("repointed alias: %v %+v", err, run)
	}
	if _, err := r.agents.SetAlias(r.ctx, "worker-alias", "member", false); err != nil {
		t.Fatal(err)
	}
	run, err = r.automation.RunNow(r.ctx, caller, out.Automation.ID)
	if err != nil || run.Outcome != domain.RunSent {
		t.Fatalf("member restored: %v %+v", err, run)
	}
}
