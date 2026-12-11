package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"strings"
	"testing"
)

func textSkill() domain.ProjectSkillContent {
	return domain.ProjectSkillContent{Name: "review", Summary: "Review changes", Source: "uploaded text", Files: map[string]string{"SKILL.md": "---\nname: review\ndescription: Review changes\n---\nRead references/checklist.md.\n", "references/checklist.md": "Check the tests.\n"}}
}
func TestProjectSkillTextPolicy(t *testing.T) {
	if err := app.ValidateProjectSkill(textSkill()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, path, body string }{
		{"escape", "../escape.md", "text"}, {"windows", "C:/escape.txt", "text"}, {"script", "scripts/run.md", "text"}, {"binary", "asset.md", "\x00"}, {"device", "references/CON.txt", "text"}, {"extension", "run.sh", "echo hello"}, {"credential", "ref.md", "api_key = \"sk-" + strings.Repeat("A", 30) + "\""}, {"dynamic", "ref.md", "!`echo hidden`"}, {"case collision", "skill.md", "text"}, {"environment credential", "ref.txt", "ANTHROPIC_API_KEY=example-sensitive-value"}, {"hub credential", "ref.txt", "MYCO_ADMIN_TOKEN=example-sensitive-value"}, {"shebang", "run.txt", "#!/bin/sh\necho hidden"}, {"file directory collision", "SKILL.md/ref.txt", "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := textSkill()
			c.Files[tc.path] = tc.body
			if app.ValidateProjectSkill(c) == nil {
				t.Fatal("unsafe artifact accepted")
			}
		})
	}
	for _, field := range []string{"summary", "source"} {
		t.Run("credential URL in "+field, func(t *testing.T) {
			c := textSkill()
			value := "https://demo:example@invalid.example/reference"
			if field == "summary" {
				c.Summary = value
			} else {
				c.Source = value
			}
			if c.Validate() == nil {
				t.Fatal("credential URL in public metadata accepted")
			}
		})
	}
	for _, extra := range []string{"hooks: {}\n", "allowed-tools: Bash\n", "name: other\n", "unknown: true\n"} {
		c := textSkill()
		c.Files["SKILL.md"] = strings.Replace(c.Files["SKILL.md"], "description: Review changes\n", "description: Review changes\n"+extra, 1)
		if app.ValidateProjectSkill(c) == nil {
			t.Fatal("active or duplicate frontmatter accepted")
		}
	}
}
func TestProjectSkillImmutableApprovalAndPersistence(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	members := sqlite.NewMemberRepo(db)
	owner := &domain.Member{ID: "owner", Name: "owner", Role: domain.RoleMember}
	if err = members.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	projects := app.NewProjectService(sqlite.NewProjectRepo(db), sqlite.NewAgentRepo(db), security.IDs{}, app.SystemClock{})
	by := app.Actor{Member: owner}
	if _, err = projects.Create(ctx, by, owner.ID, "project", "Project", "", "team"); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewProjectSkillRepo(db)
	svc := app.NewProjectSkillService(repo, projects, members, security.IDs{}, app.SystemClock{})
	c := textSkill()
	sk, err := svc.Propose(ctx, by, "project", c, false)
	if err != nil {
		t.Fatal(err)
	}
	c.Files["SKILL.md"] = "changed outside service"
	if _, err = svc.Transition(ctx, by, "project", sk.ID, "wrong", "submit", false); err == nil {
		t.Fatal("stale digest accepted")
	}
	if _, err = svc.Transition(ctx, by, "project", sk.ID, sk.SHA256, "publish", false); err == nil {
		t.Fatal("unsubmitted draft published")
	}
	if _, err = svc.Transition(ctx, by, "project", sk.ID, sk.SHA256, "submit", false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []app.Actor{{Admin: true}, {Member: owner, Via: &domain.Agent{Name: "superagent"}}} {
		if _, err = svc.Transition(ctx, bad, "project", sk.ID, sk.SHA256, "publish", false); err == nil {
			t.Fatal("non-human published")
		}
	}
	if _, err = svc.Transition(ctx, by, "project", sk.ID, sk.SHA256, "publish", false); err != nil {
		t.Fatal(err)
	}
	next := textSkill()
	next.Files["references/checklist.md"] = "A new checklist."
	v2, err := svc.Propose(ctx, by, "project", next, false)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Version != 2 || v2.SHA256 == sk.SHA256 {
		t.Fatal("revision or digest not advanced")
	}
	for _, act := range []string{"submit", "publish"} {
		if _, err = svc.Transition(ctx, by, "project", v2.ID, v2.SHA256, act, false); err != nil {
			t.Fatal(err)
		}
	}
	// A new service/repository sees the old immutable content, retired publication,
	// audit and new current revision. CAS rejects stale independent writers.
	restarted := app.NewProjectSkillService(sqlite.NewProjectSkillRepo(db), projects, members, security.IDs{}, app.SystemClock{})
	st, err := restarted.List(ctx, by, "project")
	if err != nil {
		t.Fatal(err)
	}
	if st.Skills[0].State != "disabled" || st.Skills[0].Content.Digest() != sk.SHA256 || st.Skills[1].State != "published" || len(st.Skills[0].Events) != 4 {
		t.Fatalf("bad round trip: %+v", st)
	}
	metadata, err := restarted.List(ctx, app.Actor{Member: owner, Via: &domain.Agent{Name: "superagent"}}, "project")
	if err != nil || metadata.Skills[1].Content.Files != nil {
		t.Fatal("unapproved agent obtained bundle contents")
	}
	// A coordinator can contribute but cannot approve its own proposal. Human
	// delegation uses member IDs and is rechecked after revocation.
	coord := &domain.Agent{ID: "coord", Name: "coord", Owner: owner.ID, TokenHash: "fixture-coord"}
	if err = sqlite.NewAgentRepo(db).Create(ctx, coord); err != nil {
		t.Fatal(err)
	}
	if err = sqlite.NewProjectRepo(db).PutMember(ctx, &domain.ProjectMember{Project: sk.Project, Agent: coord.Name, Role: domain.ProjectRoleCoordinator}); err != nil {
		t.Fatal(err)
	}
	contribution := textSkill()
	contribution.Name = "team-guide"
	contribution.Files["SKILL.md"] = strings.Replace(contribution.Files["SKILL.md"], "name: review", "name: team-guide", 1)
	proposal, err := svc.Propose(ctx, app.Actor{Agent: coord}, "project", contribution, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Transition(ctx, app.Actor{Agent: coord}, "project", proposal.ID, proposal.SHA256, "submit", false); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Transition(ctx, app.Actor{Agent: coord}, "project", proposal.ID, proposal.SHA256, "publish", false); err == nil {
		t.Fatal("coordinator self-approved")
	}
	maintainer := &domain.Member{ID: "maintainer", Name: "maintainer", Role: domain.RoleMember}
	if err = members.Create(ctx, maintainer); err != nil {
		t.Fatal(err)
	}
	helper := &domain.Agent{ID: "helper", Name: "helper", Owner: maintainer.ID, TokenHash: "fixture-helper"}
	if err = sqlite.NewAgentRepo(db).Create(ctx, helper); err != nil {
		t.Fatal(err)
	}
	if err = sqlite.NewProjectRepo(db).PutMember(ctx, &domain.ProjectMember{Project: sk.Project, Agent: helper.Name, Role: domain.ProjectRoleMember}); err != nil {
		t.Fatal(err)
	}
	if err = svc.SetMaintainers(ctx, by, "project", []string{maintainer.ID}, false); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Transition(ctx, app.Actor{Member: maintainer}, "project", proposal.ID, proposal.SHA256, "publish", false); err != nil {
		t.Fatal(err)
	}
	if err = svc.SetMaintainers(ctx, by, "project", nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Transition(ctx, app.Actor{Member: maintainer}, "project", proposal.ID, proposal.SHA256, "disable", false); err == nil {
		t.Fatal("revoked maintainer still approved changes")
	}
	// Reload before the independent-writer check, as the policy changed above.
	st, err = restarted.List(ctx, by, "project")
	if err != nil {
		t.Fatal(err)
	}
	old := st.Generation
	if err = repo.Save(ctx, sk.Project, st, old); err != nil {
		t.Fatal(err)
	}
	if err = repo.Save(ctx, sk.Project, st, old); err == nil {
		t.Fatal("stale store overwrote another writer")
	}
}

func TestProjectSkillDistributionRequiresCurrentMembershipOwnerAndDigest(t *testing.T) {
	ctx := context.Background()
	db, e := sqlite.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	members := sqlite.NewMemberRepo(db)
	owner := &domain.Member{ID: "owner", Name: "owner", Role: domain.RoleMember}
	if e = members.Create(ctx, owner); e != nil {
		t.Fatal(e)
	}
	agents := sqlite.NewAgentRepo(db)
	a := &domain.Agent{ID: "a", Name: "agent", Owner: owner.ID, MachineID: "machine", TokenHash: "x", Binding: domain.Binding{Harness: "codex"}}
	if e = agents.Create(ctx, a); e != nil {
		t.Fatal(e)
	}
	projects := app.NewProjectService(sqlite.NewProjectRepo(db), agents, security.IDs{}, app.SystemClock{})
	by := app.Actor{Member: owner}
	v, e := projects.Create(ctx, by, owner.ID, "project", "Project", "", "members")
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = projects.PutMember(ctx, by, "project", "agent", app.MemberEdit{}, "owner"); e != nil {
		t.Fatal(e)
	}
	machines := sqlite.NewMachineRepo(db)
	m := &domain.Machine{ID: "machine", Name: "Mac", FingerprintHash: "fp", Owner: owner.ID, ConfirmedOwner: owner.ID}
	if e = machines.Create(ctx, m); e != nil {
		t.Fatal(e)
	}
	svc := app.NewProjectSkillService(sqlite.NewProjectSkillRepo(db), projects, members, security.IDs{}, app.SystemClock{})
	svc.SetMachines(machines)
	sk, e := svc.Propose(ctx, by, "project", textSkill(), false)
	if e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"submit", "publish"} {
		if _, e = svc.Transition(ctx, by, "project", sk.ID, sk.SHA256, action, false); e != nil {
			t.Fatal(e)
		}
	}
	got, _, e := svc.Manifest(ctx, a, "project")
	if e != nil || len(got) != 0 {
		t.Fatalf("unapproved: %v %v", got, e)
	}
	if _, _, e = svc.PrepareConsent(ctx, app.Actor{Member: owner, Via: a}, "project", sk.SHA256, m.ID); e == nil {
		t.Fatal("delegated agent approved")
	}
	pid, gen, e := svc.PrepareConsent(ctx, by, "project", sk.SHA256, m.ID)
	if e != nil || pid != v.Project.ID {
		t.Fatal(e)
	}
	pub, private, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	grant := domain.ProjectSkillGrant{Machine: m.ID, Owner: owner.ID, SHA256: sk.SHA256, Nonce: "consent-one", PublicKey: base64.RawStdEncoding.EncodeToString(pub)}
	if e = svc.Consent(ctx, by, "project", grant, gen, true); e != nil {
		t.Fatal(e)
	}
	got, grants, e := svc.Manifest(ctx, a, "project")
	if e != nil || len(got) != 1 || len(got[0].Content.Files) != 2 {
		t.Fatalf("approved: %v %v", got, e)
	}
	crossOwner := *a
	crossOwner.Owner = "another-project-member"
	if all, _, err := svc.Manifest(ctx, &crossOwner, "project"); err != nil || len(all) != 1 {
		t.Fatal("computer approval was incorrectly restricted to the agent owner's identity")
	}
	receipt := domain.ProjectSkillReceipt{SHA256: sk.SHA256, Nonce: grants[0].Nonce, Task: "task", CLIVersion: "fixture"}
	receipt.Signature = base64.RawStdEncoding.EncodeToString(ed25519.Sign(private, domain.ProjectSkillProofPayload(sk.Project, owner.ID, sk.SHA256, grant.Nonce, receipt.Task, string(a.Name), "receipt:"+receipt.CLIVersion)))

	_, epoch, e := svc.PrepareConsent(ctx, by, "project", sk.SHA256, m.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Receipt(ctx, a, "project", receipt); e != nil {
		t.Fatal(e)
	}
	// Receipt telemetry during a remote confirmation does not invalidate policy.
	if e = svc.Consent(ctx, by, "project", grant, epoch, true); e != nil {
		t.Fatalf("receipt blocked computer approval: %v", e)
	}

	if e = svc.Consent(ctx, by, "project", grant, gen, true); e == nil {
		t.Fatal("late approval overwrote newer state")
	}

	// Even byte-identical revisions cross a publication boundary: they need a
	// fresh computer nonce, so a re-publication cannot reuse an old receipt.
	copy, e := svc.Propose(ctx, by, "project", textSkill(), false)
	if e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"submit", "publish"} {
		if _, e = svc.Transition(ctx, by, "project", copy.ID, copy.SHA256, action, false); e != nil {
			t.Fatal(e)
		}
	}
	got, _, e = svc.Manifest(ctx, a, "project")
	if e != nil || len(got) != 0 {
		t.Fatal("identical re-publication inherited a computer approval")
	}
	_, gen, e = svc.PrepareConsent(ctx, by, "project", sk.SHA256, m.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Consent(ctx, by, "project", grant, gen, false); e != nil {
		t.Fatal(e)
	}
	if e = svc.Receipt(ctx, a, "project", receipt); e == nil {
		t.Fatal("revoked receipt accepted")
	}
	got, _, e = svc.Manifest(ctx, a, "project")
	if e != nil || len(got) != 0 {
		t.Fatal("revoked skill delivered")
	}
	m.Owner = "other"
	if e = machines.Save(ctx, m); e != nil {
		t.Fatal(e)
	}
	if _, _, e = svc.PrepareConsent(ctx, by, "project", sk.SHA256, m.ID); e == nil {
		t.Fatal("transferred computer inherited approval")
	}
}
