package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// A superagent joins no project: naming an agent that is still in one is
// refused (naming the project), and allowed once it has left.
func TestSuperagentRefusedWhileInProject(t *testing.T) {
	for _, via := range []string{"Set", "SetFor"} {
		t.Run(via, func(t *testing.T) {
			ctx := context.Background()
			clock := &fakeClock{t: time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)}
			db, err := sqlite.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			agents, members, projects := sqlite.NewAgentRepo(db), sqlite.NewMemberRepo(db), sqlite.NewProjectRepo(db)
			owner := &domain.Member{ID: "owner-id", Name: "owner", Role: domain.RoleMember, CreatedAt: clock.t}
			mustOK(t, members.Create(ctx, owner))
			reg := app.NewAgentService(agents, security.Tokens{}, security.IDs{}, clock, time.Minute, nil)
			got, err := reg.Register(ctx, app.RegisterInput{Name: "shroom", Binding: domain.Binding{Harness: "inbox", SessionID: "shroom"}})
			mustOK(t, err)
			got.Agent.Owner = owner.ID
			mustOK(t, agents.Save(ctx, got.Agent))
			for i, name := range []string{"alpha", "beta", "gamma", "delta", "eps", "zeta", "eta"} {
				p := &domain.Project{ID: "p-" + name, Name: name, Owner: owner.ID, Visibility: domain.ProjectMembers, CreatedAt: clock.t, UpdatedAt: clock.t}
				if i == 0 {
					p.Title = "Alpha Team"
				}
				mustOK(t, projects.Create(ctx, p))
				mustOK(t, projects.PutMember(ctx, &domain.ProjectMember{Project: p.ID, Agent: "shroom", Role: domain.ProjectRoleMember, AddedAt: clock.t}))
			}
			svc := app.NewSuperagentService(sqlite.NewSuperagentRepo(db), sqlite.NewApprovalRepo(db), agents, members, nil, nil, security.IDs{}, clock)
			svc.SetProjects(app.NewProjectService(projects, agents, security.IDs{}, clock).NamesOf)
			set := func() error {
				if via == "Set" {
					_, err := svc.Set(ctx, app.Actor{Member: owner}, "shroom")
					return err
				}
				return svc.SetFor(ctx, owner.ID, "shroom")
			}
			err = set()
			if !domain.IsCode(err, domain.CodeInvalidState) {
				t.Fatalf("set while in projects: %v", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, "Alpha Team (alpha)") || !strings.Contains(msg, "and 2 more") || strings.Contains(msg, "zeta") {
				t.Fatalf("refusal should name the first projects and count the rest: %q", msg)
			}
			var de *domain.Error
			if !errors.As(err, &de) || !strings.Contains(de.Suggestion, "remove it from those projects") {
				t.Fatalf("suggestion: %+v", de)
			}
			if a, _ := svc.Of(ctx, owner.ID); a != nil {
				t.Fatalf("refused agent became superagent: %v", a.Name)
			}
			mustOK(t, projects.DeleteAgent(ctx, "shroom"))
			if err := set(); err != nil {
				t.Fatalf("set after leaving projects: %v", err)
			}
			if a, _ := svc.Of(ctx, owner.ID); a == nil || a.Name != "shroom" {
				t.Fatalf("superagent = %v", a)
			}
		})
	}
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
