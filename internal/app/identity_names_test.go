package app_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type identityFixture struct {
	db         *sql.DB
	agents     *app.AgentService
	enroll     *app.EnrollmentService
	members    *app.MemberService
	memberRepo *sqlite.MemberRepo
}

func identitySetup(t *testing.T) *identityFixture {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ar, mr := sqlite.NewAgentRepo(db), sqlite.NewMemberRepo(db)
	ids, clock, tokens := security.IDs{}, app.SystemClock{}, security.Tokens{}
	console := app.NewConsoleService(sqlite.NewConsoleTokenRepo(db), tokens, ids, clock)
	console.SetPairings(sqlite.NewConsolePairingRepo(db))
	f := &identityFixture{db: db, memberRepo: mr,
		agents:  app.NewAgentService(ar, tokens, ids, clock, time.Minute, nil),
		enroll:  app.NewEnrollmentService(sqlite.NewEnrollmentRepo(db), ar, tokens, ids, clock),
		members: app.NewMemberService(mr, console, app.NewAuditService(sqlite.NewAuditRepo(db), ids, clock, nil), ids, clock)}
	f.agents.SetAliases(sqlite.NewAliasRepo(db))
	f.enroll.SetAliases(sqlite.NewAliasRepo(db))
	return f
}

func identityConflict(t *testing.T, err error) {
	t.Helper()
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != domain.CodeConflict || de.Suggestion == "" {
		t.Fatalf("want structured name conflict with suggestion, got %v", err)
	}
}

func (f *identityFixture) member(t *testing.T, name string) {
	t.Helper()
	// Direct storage allows a mixed-case legacy member fixture.
	if err := f.memberRepo.Create(context.Background(), &domain.Member{ID: "mem_" + name, Name: name, Role: domain.RoleMember, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityNamesRegisterAndAlias(t *testing.T) {
	ctx := context.Background()
	for _, dry := range []bool{false, true} {
		t.Run(map[bool]string{false: "write", true: "dry-run"}[dry], func(t *testing.T) {
			f := identitySetup(t)
			f.member(t, "Reserved")
			_, err := f.agents.Register(ctx, app.RegisterInput{Name: "reserved", DryRun: dry})
			identityConflict(t, err)
			_, err = f.agents.Register(ctx, app.RegisterInput{Name: "bot"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.agents.SetAlias(ctx, "reserved", "bot", dry)
			identityConflict(t, err)
			if _, err := sqlite.NewAgentRepo(f.db).Get(ctx, "reserved"); !domain.IsCode(err, domain.CodeNotFound) {
				t.Fatalf("agent was created: %v", err)
			}
			if _, err := sqlite.NewAliasRepo(f.db).Get(ctx, "reserved"); !domain.IsCode(err, domain.CodeNotFound) {
				t.Fatalf("alias was created: %v", err)
			}
		})
	}
}

func TestIdentityNamesEnroll(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, requested, reserved string }{
		{"explicit", "cloud-reserved", "Cloud-Reserved"},
		{"derived", "", "Cloud-Yjnyiug5"},
	} {
		for _, dry := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/write", true: "/dry-run"}[dry], func(t *testing.T) {
				f := identitySetup(t)
				f.member(t, tc.reserved)
				e, tok, err := f.enroll.Create(ctx, app.CreateEnrollmentInput{NamePrefix: "cloud-", Harness: "claude-cloud", MaxUses: 1})
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.enroll.Enroll(ctx, tok, app.EnrollInput{Name: tc.requested, Binding: cloud("session_01CewNoAL2FdwDRtyJNyiuG5"), DryRun: dry})
				identityConflict(t, err)
				stored, err := f.enroll.Get(ctx, e.ID)
				if err != nil || stored.Uses != 0 {
					t.Fatalf("failed enrollment consumed a use: %+v %v", stored, err)
				}
				all, err := f.agents.List(ctx, app.AgentFilter{})
				if err != nil || len(all) != 0 {
					t.Fatalf("failed enrollment created agent: %+v %v", all, err)
				}
			})
		}
	}
}

func TestIdentityNamesMemberInviteAndRename(t *testing.T) {
	ctx := context.Background()
	for _, alias := range []bool{false, true} {
		t.Run(map[bool]string{false: "agent", true: "alias"}[alias], func(t *testing.T) {
			f := identitySetup(t)
			if _, err := f.agents.Register(ctx, app.RegisterInput{Name: "bot"}); err != nil {
				t.Fatal(err)
			}
			name := "bot"
			if alias {
				name = "bot-alias"
				if _, err := f.agents.SetAlias(ctx, name, "bot", false); err != nil {
					t.Fatal(err)
				}
			}
			// Member parsing normalizes uppercase before the collision check.
			requested := "BOT"
			if alias {
				requested = "BOT-ALIAS"
			}
			_, _, err := f.members.Invite(ctx, app.Actor{Admin: true}, app.InviteInput{Name: requested})
			identityConflict(t, err)
			f.member(t, "person")
			_, err = f.members.Update(ctx, app.Actor{Admin: true}, "person", app.UpdateInput{Name: requested})
			identityConflict(t, err)
			m, err := f.memberRepo.GetByName(ctx, "person")
			if err != nil || m.Name != "person" {
				t.Fatalf("failed rename mutated member: %+v %v", m, err)
			}
			if _, err = f.memberRepo.GetByName(ctx, name); !domain.IsCode(err, domain.CodeNotFound) {
				t.Fatalf("conflicting member exists: %v", err)
			}
		})
	}
}

func TestIdentityNamesRemovedMemberStillReserved(t *testing.T) {
	f := identitySetup(t)
	ctx := context.Background()
	f.member(t, "reserved")
	if _, err := f.members.Remove(ctx, app.Actor{Admin: true}, "reserved"); err != nil {
		t.Fatal(err)
	}
	_, err := f.agents.Register(ctx, app.RegisterInput{Name: "reserved"})
	identityConflict(t, err)
}

func TestIdentityNamesBootstrapAvoidsAgentAndAlias(t *testing.T) {
	f := identitySetup(t)
	ctx := context.Background()
	if _, err := f.agents.Register(ctx, app.RegisterInput{Name: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.SetAlias(ctx, "owner-2", "owner", false); err != nil {
		t.Fatal(err)
	}
	owner, err := f.members.Bootstrap(ctx, nil)
	if err != nil || owner.Name != "owner-3" {
		t.Fatalf("bootstrap: %+v %v", owner, err)
	}
	again, err := f.members.Bootstrap(ctx, nil)
	if err != nil || again.ID != owner.ID {
		t.Fatalf("bootstrap not idempotent: %+v %v", again, err)
	}
}

// Spawn and fork ultimately enroll through the machine credential; both the
// fixed machine node name and a requested spawned session name are protected.
func TestIdentityNamesMachineEnrollmentAndSpawn(t *testing.T) {
	f := identitySetup(t)
	ctx := context.Background()
	_, link, err := f.enroll.Create(ctx, app.CreateEnrollmentInput{Kind: domain.EnrollmentLink, NamePrefix: "box-"})
	if err != nil {
		t.Fatal(err)
	}
	joined, err := f.enroll.Join(ctx, link, app.JoinInput{Machine: "box"})
	if err != nil {
		t.Fatal(err)
	}
	machineName := domain.MachineNodeName(joined.Machine.NamePrefix)
	f.member(t, strings.ToUpper(machineName))
	_, err = f.enroll.Enroll(ctx, joined.Token, app.EnrollInput{Binding: domain.Binding{Harness: domain.HarnessMachine, SessionID: "machine:box:user", Environment: "box"}})
	identityConflict(t, err)
	f.member(t, strings.ToUpper(joined.Machine.NamePrefix+"spawned"))
	_, err = f.enroll.Enroll(ctx, joined.Token, app.EnrollInput{Name: joined.Machine.NamePrefix + "spawned", Binding: domain.Binding{Harness: "codex", SessionID: "spawn-session", Environment: "box"}})
	identityConflict(t, err)
}

func TestIdentityNamesAliasRepointLegacyCollision(t *testing.T) {
	f := identitySetup(t)
	ctx := context.Background()
	for _, n := range []string{"bot", "next-bot"} {
		if _, err := f.agents.Register(ctx, app.RegisterInput{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.agents.SetAlias(ctx, "reserved", "bot", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`DROP TRIGGER member_agent_name_insert`); err != nil {
		t.Fatal(err)
	}
	f.member(t, "Reserved")
	for _, dry := range []bool{false, true} {
		_, err := f.agents.SetAlias(ctx, "reserved", "next-bot", dry)
		identityConflict(t, err)
	}
	alias, err := sqlite.NewAliasRepo(f.db).Get(ctx, "reserved")
	if err != nil || alias.Target != "bot" {
		t.Fatalf("conflicting alias was repointed: %+v %v", alias, err)
	}
}
