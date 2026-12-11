package console_test

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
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

func TestProjectSkillOfflineRevokePreservesCleanupResult(t *testing.T) {
	r := newRig(t)
	target, err := url.Parse(r.hubURL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var revoked atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && req.URL.Path == "/v1/projects/project/skill-computers/offline" {
			var in api.ProjectSkillConsentRequest
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil || in.Allow || in.SHA256 != "reviewed-digest" {
				t.Errorf("wrong revoke request: %+v, %v", in, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			revoked.Add(1)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]bool{"allowed": false, "local_cleanup_pending": true})
			return
		}
		proxy.ServeHTTP(w, req)
	}))
	defer hub.Close()
	code, saved, raw := r.do(http.MethodPost, "/app/hubs", map[string]string{"name": "Offline revoke", "url": hub.URL, "token": r.consoleToken("test-mac")})
	if code != http.StatusCreated {
		t.Fatalf("hub %d %s", code, raw)
	}
	code, result, raw := r.do(http.MethodPost, "/app/hubs/"+saved["id"].(string)+"/projects/project/skill-computers/offline", api.ProjectSkillConsentRequest{SHA256: "reviewed-digest", Allow: false})
	if code != http.StatusOK || result["allowed"] != false || result["local_cleanup_pending"] != true || revoked.Load() != 1 {
		t.Fatalf("cleanup result lost: status=%d response=%s calls=%d", code, raw, revoked.Load())
	}
}
