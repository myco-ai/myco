package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestProjectSkillCLITextDirectoryAndDryRun(t *testing.T) {
	hub := newHub(t)
	admin, e := client.New(hub, "admin-token-123456")
	if e != nil {
		t.Fatal(e)
	}
	token, e := admin.CreateConsoleToken(context.Background(), "skill-cli")
	if e != nil {
		t.Fatal(e)
	}
	state := t.TempDir()
	h := &harnessT{t: t, env: map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": token.Token, "MYCO_CONFIG": filepath.Join(state, "config.yaml")}}
	if code, _, err := h.run("project", "create", "--name", "project"); code != 0 {
		t.Fatalf("create: %d %s", code, err)
	}
	dir := t.TempDir()
	if e = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: Review\n---\nCheck tests."), 0600); e != nil {
		t.Fatal(e)
	}
	args := []string{"project", "skill", "propose", "--name", "project", "--dir", dir, "--source", "uploaded text"}
	if code, _, err := h.run(append(args, "--dry-run")...); code != 10 {
		t.Fatalf("dry run: %d %s", code, err)
	}
	if code, raw, err := h.run("project", "skill", "list", "--name", "project"); code != 0 {
		t.Fatal(err)
	} else {
		var list api.ProjectSkillList
		if e = json.Unmarshal([]byte(raw), &list); e != nil || len(list.Skills) != 0 {
			t.Fatalf("dry run wrote %s %v", raw, e)
		}
	}
	code, raw, err := h.run(args...)
	if code != 0 {
		t.Fatalf("propose: %d %s", code, err)
	}
	var sk api.ProjectSkill
	if e = json.Unmarshal([]byte(raw), &sk); e != nil {
		t.Fatal(e)
	}
	for _, action := range []string{"submit", "publish"} {
		if code, _, err = h.run("project", "skill", action, "--name", "project", "--id", sk.ID, "--sha256", sk.SHA256); code != 0 {
			t.Fatalf("%s: %d %s", action, code, err)
		}
	}
	if code, _, err = h.run("schema", "project", "skill"); code != 0 {
		t.Fatalf("schema: %d %s", code, err)
	}
	if e = os.WriteFile(filepath.Join(dir, "run.sh"), []byte("echo bad"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = readProjectSkill(dir, "upload"); e == nil {
		t.Fatal("script package accepted")
	}
}
