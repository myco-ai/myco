package console_test

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"testing"
)

func TestProjectSkillReviewThroughApp(t *testing.T) {
	r := newRig(t)
	code, hub, raw := r.do(http.MethodPost, "/app/hubs", map[string]string{"name": "Test", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("hub %d %s", code, raw)
	}
	base := "/app/hubs/" + hub["id"].(string) + "/projects/project"
	if code, _, raw = r.do(http.MethodPost, "/app/hubs/"+hub["id"].(string)+"/projects", map[string]string{"name": "project"}); code != 201 {
		t.Fatalf("create %d %s", code, raw)
	}
	in := api.ProjectSkillContent{Name: "review", Summary: "Review", Source: "upload", Files: map[string]string{"SKILL.md": "---\nname: review\ndescription: Review\n---\nCheck tests"}}
	code, _, raw = r.do(http.MethodPost, base+"/skills", in)
	if code != 201 {
		t.Fatalf("propose %d %s", code, raw)
	}
	var sk api.ProjectSkill
	if err := json.Unmarshal(raw, &sk); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"submit", "publish"} {
		if code, _, raw = r.do(http.MethodPost, base+"/skills/"+sk.ID+"/actions", api.ProjectSkillAction{SHA256: sk.SHA256, Action: action}); code != 200 {
			t.Fatalf("%s %d %s", action, code, raw)
		}
	}
	code, _, raw = r.do(http.MethodGet, base+"/skills", nil)
	var list api.ProjectSkillList
	if err := json.Unmarshal(raw, &list); err != nil || code != 200 || list.Protocol != 1 || !list.CanPublish || len(list.Skills) != 1 || list.Skills[0].Content.Files != nil {
		t.Fatalf("list %d %s %v", code, raw, err)
	}
	code, _, raw = r.do(http.MethodGet, base+"/skills/"+sk.ID, nil)
	if err := json.Unmarshal(raw, &sk); err != nil || code != 200 || sk.Content.Files["SKILL.md"] == "" {
		t.Fatalf("review contents %d %s %v", code, raw, err)
	}
}
