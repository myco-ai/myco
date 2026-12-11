package integration_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/machinenode"
	"github.com/myco-ai/myco/internal/projectskills"
)

func TestProjectSkillOwnerApprovalAndTaskBoundDistribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(ctx(t), 30*time.Second)
	defer cancel()
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	token, e := admin.CreateConsoleToken(ctx, "skills-test")
	if e != nil {
		t.Fatal(e)
	}
	owner := h.client(token.Token)
	who, e := owner.Whoami(ctx)
	if e != nil || who.Member == nil {
		t.Fatalf("owner identity: %v %+v", e, who)
	}
	node := h.client(h.register(api.RegisterRequest{Name: "machine", Binding: api.Binding{Harness: "machine"}}))
	if e = node.ReportMachine(ctx, api.MachineReport{Fingerprint: "project-skills-test-fingerprint", Name: "Mac", OS: "darwin"}); e != nil {
		t.Fatal(e)
	}
	me, e := node.Me(ctx)
	if e != nil || me.MachineID == "" {
		t.Fatalf("node machine %v %+v", e, me)
	}
	if e = node.ConfirmMachineOwner(ctx, who.Member.ID); e != nil {
		t.Fatal(e)
	}
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude", SessionID: "session"}}))
	if e = worker.ReportMachine(ctx, api.MachineReport{Fingerprint: "project-skills-test-fingerprint", Name: "Mac", OS: "darwin"}); e != nil {
		t.Fatal(e)
	}
	if _, e = owner.CreateProject(ctx, api.CreateProjectRequest{Name: "project"}); e != nil {
		t.Fatal(e)
	}
	if _, e = owner.PutProjectMember(ctx, "project", "worker", api.ProjectMemberRequest{}); e != nil {
		t.Fatal(e)
	}
	content := api.ProjectSkillContent{Name: "review", Summary: "Review", Source: "uploaded text", Files: map[string]string{"SKILL.md": "---\nname: review\ndescription: Review\n---\nRead refs/checks.md.", "refs/checks.md": "Check tests."}}
	sk, e := worker.ProposeProjectSkill(ctx, "project", content, false)
	if e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"submit", "publish"} {
		_, e = owner.ActProjectSkill(ctx, "project", sk.ID, api.ProjectSkillAction{SHA256: sk.SHA256, Action: action}, false)
		if e != nil {
			t.Fatal(e)
		}
	}
	_, e = worker.ActProjectSkill(ctx, "project", sk.ID, api.ProjectSkillAction{SHA256: sk.SHA256, Action: "disable"}, false)
	if ce, ok := client.AsError(e); !ok || ce.Code != "permission_denied" {
		t.Fatalf("agent disable %v", e)
	}
	if view, e := worker.GetProjectSkill(ctx, "project", sk.ID); e != nil || view.Content.Files != nil {
		t.Fatalf("agent got unapproved contents %v %+v", e, view)
	}
	sent, e := owner.ConsoleSend(ctx, api.SendRequest{To: "worker", Body: "review", Project: "project"})
	if e != nil {
		t.Fatal(e)
	}
	task := sent.Message.ID
	if _, e = worker.Pull(ctx, 1, 0); e != nil {
		t.Fatal(e)
	}
	if e = worker.Ack(ctx, task); e != nil {
		t.Fatal(e)
	}
	before, e := worker.ProjectSkillManifest(ctx, "project", task)
	if e != nil || len(before.Skills) != 0 {
		t.Fatalf("unapproved manifest: %v %+v", e, before)
	}
	state := t.TempDir()
	hub := "https://fixture.invalid/w/test"
	machineNode := &machinenode.Node{Deps: machinenode.Deps{OwnerCheck: func(context.Context) error { return nil }, SkillConsent: func(_ context.Context, c *api.ProjectSkillComputerConsent) error {
		if c.Owner != who.Member.ID {
			t.Error("owner was not bound")
		}
		if err := projectskills.Approve(state, hub, *c); err != nil {
			return err
		}
		saved, err := projectskills.LoadConsent(state, hub, c.Project, c.SHA256)
		if err != nil {
			return err
		}
		*c = saved
		return nil
	}}}
	done := make(chan error, 1)
	go func() {
		done <- owner.ConsentProjectSkill(ctx, "project", me.MachineID, api.ProjectSkillConsentRequest{SHA256: sk.SHA256, Allow: true}, false)
	}()
	msgs, e := node.Pull(ctx, 1, 5*time.Second)
	if e != nil || len(msgs) != 1 {
		t.Fatalf("node delivery %v %+v", e, msgs)
	}
	if e = node.Ack(ctx, msgs[0].ID); e != nil {
		t.Fatal(e)
	}
	result, e := machineNode.Run(ctx, harness.Request{From: msgs[0].From, Body: msgs[0].Body})
	if e != nil {
		t.Fatal(e)
	}
	var response api.SpawnResult
	_ = json.Unmarshal([]byte(result.Output), &response)
	if response.SkillConsent == nil {
		t.Fatal("computer did not acknowledge the approval")
	}
	if _, e = node.Reply(ctx, msgs[0].ID, result.Output, false); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	manifest, e := worker.ProjectSkillManifest(ctx, "project", task)
	if e != nil || len(manifest.Skills) != 1 {
		t.Fatalf("approved manifest %v %+v", e, manifest)
	}
	g := manifest.Grants[0]
	if manifest.Skills[0].Content.Files != nil || g.Nonce != "" {
		t.Fatal("catalog disclosed body or private computer proof")
	}
	c, e := projectskills.LoadConsent(state, hub, sk.Project, g.SHA256)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = worker.ProjectSkillBundle(ctx, "project", sk.ID, api.ProjectSkillBundleRequest{Task: task, SHA256: g.SHA256, Nonce: "wrong-proof"}); e == nil {
		t.Fatal("self-reported machine identity was sufficient")
	}
	if _, e = worker.ProjectSkillBundle(ctx, "project", sk.ID, api.ProjectSkillBundleRequest{Task: task, SHA256: g.SHA256, Nonce: c.Nonce}); e == nil {
		t.Fatal("public machine confirmation was sufficient to download text")
	}
	signature, e := projectskills.Sign(state, hub, c, task, "worker", "bundle")
	if e != nil {
		t.Fatal(e)
	}
	bundle, e := worker.ProjectSkillBundle(ctx, "project", sk.ID, api.ProjectSkillBundleRequest{Task: task, SHA256: g.SHA256, Nonce: c.Nonce, Signature: signature})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = projectskills.Materialize(state, hub, c, *bundle); e != nil {
		t.Fatal(e)
	}
	if e = worker.ProjectSkillReceipt(ctx, "project", domain.ProjectSkillReceipt{SHA256: g.SHA256, Nonce: c.Nonce, Task: task, CLIVersion: "fixture-cli", Signature: signature}); e == nil {
		t.Fatal("bundle proof was accepted as a delivery receipt")
	}
	receiptSig, e := projectskills.Sign(state, hub, c, task, "worker", "receipt:fixture-cli")
	if e != nil {
		t.Fatal(e)
	}
	if e = worker.ProjectSkillReceipt(ctx, "project", domain.ProjectSkillReceipt{SHA256: g.SHA256, Nonce: c.Nonce, Task: task, CLIVersion: "fixture-cli", Signature: receiptSig}); e != nil {
		t.Fatal(e)
	}
	if _, e = worker.ProjectSkillManifest(ctx, "project", "someone-elses-task"); e == nil {
		t.Fatal("foreign task fetched contents")
	}
	if _, e = owner.ActProjectSkill(ctx, "project", sk.ID, api.ProjectSkillAction{SHA256: sk.SHA256, Action: "disable"}, false); e != nil {
		t.Fatal(e)
	}
	manifest, e = worker.ProjectSkillManifest(ctx, "project", task)
	if e != nil || len(manifest.Skills) != 0 {
		t.Fatal("disabled digest still delivered")
	}
}
