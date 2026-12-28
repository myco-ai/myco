package console_test

import (
	"context"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

// What an agent pushes forward (myco track), through the App's backend:
// listed for its chat, a person's step sent back with what to change, asked
// again and approved, and another one stopped.
func TestTracksThroughTheApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "pm", Binding: api.Binding{Harness: "claude", SessionID: "s-pm"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	pm, err := client.New(r.hubURL, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	code, h, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, h)
	}
	base := "/app/hubs/" + h["id"].(string) + "/tracks"
	if code, m, raw := r.do("GET", base+"?agent=pm&state=recent", nil); code != 200 || len(m["tracks"].([]any)) != 0 {
		t.Fatalf("none yet: %d %s", code, raw)
	}
	tr, err := pm.StartTrack(ctx, api.TrackCreate{Title: "New site", Steps: []api.TrackStepInput{{Title: "Sign off", Who: "@owner"}, {Title: "Go live"}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if tr.WaitingFor == "" {
		t.Fatalf("waits for nobody: %+v", tr)
	}
	if code, m, raw := r.do("GET", base+"?agent=pm&state=recent", nil); code != 200 || len(m["tracks"].([]any)) != 1 {
		t.Fatalf("list: %d %s", code, raw)
	}
	decide := base + "/" + tr.ID + "/decide"
	step := tr.Steps[0].ID
	if code, _, raw := r.do("POST", decide, map[string]any{"step": step, "round": 1, "approve": false}); code != 400 {
		t.Fatalf("changes without saying what: %d %s", code, raw)
	}
	if code, m, raw := r.do("POST", decide, map[string]any{"step": step, "round": 1, "approve": false, "note": "a darker button"}); code != 200 || m["waiting_for"] != nil {
		t.Fatalf("changes: %d %s", code, raw)
	}
	if _, err := pm.ChangeTrack(ctx, tr.ID, api.TrackUpdate{Action: "ask"}, false); err != nil {
		t.Fatal(err)
	}
	// An answer to the version before does not pass for the new one.
	if code, _, raw := r.do("POST", decide, map[string]any{"step": step, "round": 1, "approve": true}); code != 409 {
		t.Fatalf("an old round: %d %s", code, raw)
	}
	if code, m, raw := r.do("POST", decide, map[string]any{"step": step, "round": 2, "approve": true, "body": "Approved, carry on."}); code != 200 || m["steps"].([]any)[1].(map[string]any)["state"] != "doing" {
		t.Fatalf("approve: %d %s", code, raw)
	}
	if code, m, raw := r.do("POST", base+"/"+tr.ID+"/drop", map[string]string{"body": "Leave it."}); code != 200 || m["state"] != "dropped" {
		t.Fatalf("drop: %d %s", code, raw)
	}
}
