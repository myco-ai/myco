package projectskills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestComputerConsentAndImmutableTextMaterialization(t *testing.T) {
	state := t.TempDir()
	hub := "https://hub.invalid/w/one"
	sk := domain.ProjectSkill{Project: "project", Content: domain.ProjectSkillContent{Name: "review", Summary: "Review", Source: "upload", Files: map[string]string{"SKILL.md": "---\nname: review\ndescription: Review\n---\nInstructions", "refs/checks.txt": "Check tests"}}}
	sk.SHA256 = sk.Content.Digest()
	c := Consent{Project: sk.Project, Owner: "owner", SHA256: sk.SHA256, Nonce: "grant1", Allow: true}
	if _, e := Materialize(state, hub, c, sk); e == nil {
		t.Fatal("Hub grant alone materialized contents")
	}
	if e := Approve(state, hub, c); e != nil {
		t.Fatal(e)
	}
	saved, err := LoadConsent(state, hub, c.Project, c.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := Sign(state, hub, saved, "task", "agent", "bundle")
	if err != nil {
		t.Fatal(err)
	}
	grant := domain.ProjectSkillGrant{Owner: saved.Owner, SHA256: saved.SHA256, Nonce: saved.Nonce, PublicKey: saved.PublicKey}
	if !domain.VerifyProjectSkillProof(grant, saved.Project, "task", "agent", "bundle", signature) {
		t.Fatal("valid computer signature refused")
	}
	for _, binding := range [][3]string{{"other-task", "agent", "bundle"}, {"task", "other-agent", "bundle"}, {"task", "agent", "receipt:version"}} {
		if domain.VerifyProjectSkillProof(grant, saved.Project, binding[0], binding[1], binding[2], signature) {
			t.Fatal("signature crossed a request boundary")
		}
	}
	public, _ := json.Marshal(saved)
	if strings.Contains(string(public), "private_key") {
		t.Fatal("private signing key crossed the public confirmation boundary")
	}
	if Approved(state, "https://hub.invalid/w/two", c) {
		t.Fatal("cross-workspace consent")
	}
	other := c
	other.Owner = "other"
	if Approved(state, hub, other) {
		t.Fatal("cross-owner consent")
	}
	p, e := Materialize(state, hub, c, sk)
	if e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(filepath.Dir(p), "refs/checks.txt")); e != nil || string(b) != "Check tests" {
		t.Fatalf("references: %s %v", b, e)
	}
	if e = os.Chmod(p, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(p, []byte("tampered"), 0600); e != nil {
		t.Fatal(e)
	}
	p2, e := Materialize(state, hub, c, sk)
	if e != nil || p2 == p {
		t.Fatalf("reused modified cache: %s %v", p2, e)
	}
	sk.Content.Files["SKILL.md"] = "tampered"
	if _, e = Materialize(state, hub, c, sk); e == nil {
		t.Fatal("digest mismatch accepted")
	}
	c.Allow = false
	if e = Approve(state, hub, c); e != nil {
		t.Fatal(e)
	}
	if Approved(state, hub, c) {
		t.Fatal("revoked consent")
	}
	c.Project = "../escape"
	if e = Approve(state, hub, c); e == nil {
		t.Fatal("consent path escape")
	}
}
