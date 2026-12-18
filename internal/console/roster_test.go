package console_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

// A project's member roster (GET /v1/roster), read through the App's
// backend: every member with its note, runtime, quota and load. Read-only.
func TestRosterThroughTheApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker", Description: "does work",
		Binding: api.Binding{Harness: "claude", SessionID: "s-worker"}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "other"}, false); err != nil {
		t.Fatal(err)
	}
	code, h, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %s", code, raw)
	}
	base := "/app/hubs/" + h["id"].(string)
	if code, _, raw := r.do("POST", base+"/projects", map[string]string{"name": "website"}); code != 201 {
		t.Fatalf("create project: %d %s", code, raw)
	}
	code, _, raw = r.do("PUT", base+"/projects/website/members/worker", map[string]string{"role": "coordinator", "note": "拆任务、验收"})
	if code != 200 {
		t.Fatalf("add member: %d %s", code, raw)
	}

	code, _, raw = r.do("GET", base+"/roster?project=website", nil)
	if code != 200 {
		t.Fatalf("roster: %d %s", code, raw)
	}
	var out api.Roster
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode roster: %v %s", err, raw)
	}
	if out.Version != 1 || out.Project != "website" || len(out.Members) != 1 {
		t.Fatalf("roster shape: %s", raw)
	}
	m := out.Members[0]
	if m.Name != "worker" || m.Role != "coordinator" || m.Note != "拆任务、验收" || m.Description != "does work" || m.CLI != "claude" || m.Kind != "agent" {
		t.Fatalf("member row: %+v", m)
	}
	if out.Pools == nil {
		t.Fatalf("pools must be an array: %s", raw)
	}

	// Without a project: every agent the caller can see.
	code, _, raw = r.do("GET", base+"/roster", nil)
	if code != 200 {
		t.Fatalf("all agents roster: %d %s", code, raw)
	}
	out = api.Roster{}
	if err := json.Unmarshal(raw, &out); err != nil || out.Project != "" || len(out.Members) != 2 {
		t.Fatalf("all agents: %v %s", err, raw)
	}
}
