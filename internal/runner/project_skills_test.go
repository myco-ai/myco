package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/projectskills"
)

type skillHub struct {
	*fakeHub
	manifest api.ProjectSkillManifest
	receipts []domain.ProjectSkillReceipt
	projects []string
}

func (h *skillHub) ProjectSkillManifest(_ context.Context, project, task string) (*api.ProjectSkillManifest, error) {
	h.projects = append(h.projects, project+":"+task)
	return &h.manifest, nil
}
func (h *skillHub) ProjectSkillReceipt(_ context.Context, _ string, r domain.ProjectSkillReceipt) error {
	if !domain.VerifyProjectSkillProof(h.manifest.Grants[0], h.manifest.Skills[0].Project, r.Task, "agent", "receipt:"+r.CLIVersion, r.Signature) {
		return fmt.Errorf("invalid runner receipt proof")
	}
	h.receipts = append(h.receipts, r)
	return nil
}

func TestProjectSkillsEachTaskRequiresComputerConsentAndNewDigest(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	hubURL := "https://example.invalid/w/one"
	sk := domain.ProjectSkill{Project: "project", State: "published", Version: 1, Content: domain.ProjectSkillContent{Name: "review", Summary: "Review", Source: "upload", Files: map[string]string{"SKILL.md": "---\nname: review\ndescription: Review\n---\nUse this text"}}}
	sk.SHA256 = sk.Content.Digest()
	grant := domain.ProjectSkillGrant{Machine: "m", Owner: "owner", SHA256: sk.SHA256, Nonce: "consent"}
	hub := &skillHub{fakeHub: newFakeHub(), manifest: api.ProjectSkillManifest{Skills: []api.ProjectSkill{sk}, Grants: []domain.ProjectSkillGrant{grant}}}
	m := api.Message{ID: "first", Project: "project", Type: "task", From: "person", To: "agent", ThreadID: "thread"}
	var prompts []string
	h := fakeHarness{fn: func(r harness.Request) (harness.Result, error) {
		prompts = append(prompts, r.Prompt)
		return harness.Result{Output: "ok", SessionID: "session"}, nil
	}}
	r := New(hub, h, NewMemorySessions(), nil, Options{Self: "agent", Once: true, SkillStateDir: state, HubURL: hubURL}, quiet())
	run := func() {
		hub.queue = []api.Message{m}
		hub.status[m.ID] = "delivered"
		if err := r.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if strings.Contains(prompts[0], sk.SHA256) || len(hub.receipts) != 0 {
		t.Fatal("Hub grant bypassed local consent")
	}
	consent := projectskills.Consent{Project: sk.Project, Owner: grant.Owner, SHA256: sk.SHA256, Nonce: grant.Nonce, Allow: true}
	if err := projectskills.Approve(state, hubURL, consent); err != nil {
		t.Fatal(err)
	}
	saved, e := projectskills.LoadConsent(state, hubURL, sk.Project, sk.SHA256)
	if e != nil {
		t.Fatal(e)
	}
	hub.manifest.Grants[0].PublicKey = saved.PublicKey
	m.ID = "second"
	run()
	if !strings.Contains(prompts[1], sk.SHA256) || !strings.Contains(prompts[1], "SKILL.md") || len(hub.receipts) != 1 || hub.receipts[0].Task != "second" {
		t.Fatal("runner catalog or authenticated receipt was missing")
	}
	// A published update is not authorized by a same-name older digest.
	hub.manifest.Skills[0].Content.Files["SKILL.md"] += "\nChanged"
	hub.manifest.Skills[0].SHA256 = hub.manifest.Skills[0].Content.Digest()
	hub.manifest.Grants[0].SHA256 = hub.manifest.Skills[0].SHA256
	m.ID = "third"
	run()
	if strings.Contains(prompts[2], "Changed") || len(hub.receipts) != 1 {
		t.Fatal("update inherited approval")
	}
	m.ID = "fourth"
	m.Project = ""
	run()
	if !strings.Contains(prompts[3], "do not reuse catalogs") || len(hub.projects) != 3 {
		t.Fatal("cross-project catalog leaked")
	}
}

func (h *skillHub) ProjectSkillBundle(_ context.Context, _, _ string, in api.ProjectSkillBundleRequest) (*api.ProjectSkill, error) {
	if len(h.manifest.Grants) == 0 || h.manifest.Grants[0].Nonce != in.Nonce || !domain.VerifyProjectSkillProof(h.manifest.Grants[0], h.manifest.Skills[0].Project, in.Task, "agent", "bundle", in.Signature) {
		return nil, fmt.Errorf("no computer proof")
	}
	return &h.manifest.Skills[0], nil
}
