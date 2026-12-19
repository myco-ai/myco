package console_test

import (
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"testing"
)

func TestTaskWaitingProxyUsesSignedInMember(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "codex", SessionID: "native-fixture"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.admin.CreateProject(ctx, api.CreateProjectRequest{Name: "acme"}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.admin.PutProjectMember(ctx, "acme", "worker", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	sent, err := r.admin.ConsoleSend(ctx, api.SendRequest{To: "worker", Project: "acme", Body: "work"})
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := client.New(r.hubURL, reg.Token)
	if _, err = worker.Pull(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	q, _, err := worker.Ask(ctx, sent.Message.ID, "Choose deployment", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, m, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-app")})
	if code != 201 {
		t.Fatalf("add Hub: %d %s", code, raw)
	}
	base := "/app/hubs/" + m["id"].(string) + "/tasks/waiting?project=acme&for=%40console%3Aowner"
	code, _, raw = r.do("GET", base+"&limit=1", nil)
	var out api.TaskWaiting
	if err = json.Unmarshal(raw, &out); err != nil || code != 200 || len(out.Items) != 1 || out.Items[0].QuestionID != q.ID || out.Items[0].Agent.Binding.SessionID != "native-fixture" {
		t.Fatalf("waiting proxy: %d %s %v", code, raw, err)
	}
	if code, _, raw = r.do("GET", base+"&limit=bogus", nil); code != 400 {
		t.Fatalf("invalid limit: %d %s", code, raw)
	}
}
