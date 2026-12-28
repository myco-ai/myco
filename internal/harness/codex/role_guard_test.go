package codex

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

// A project coordinator's turn runs read-only, with network for myco,
// whatever access the agent has; an unlock lifts that.
func TestAppServerCoordinatorTurnIsReadOnly(t *testing.T) {
	for _, unlocked := range []bool{false, true} {
		c, req, path := fakeCodex(t, "")
		req.Access = harness.AccessFull
		req.RoleGuard = &harness.RoleGuard{Project: "demo", Unlocked: unlocked}
		if _, e := c.Run(context.Background(), req); e != nil {
			t.Fatal(e)
		}
		found := false
		for _, x := range readFakeLog(t, path) {
			if x.Method != "turn/start" {
				continue
			}
			found = true
			var p struct {
				SandboxPolicy struct {
					Type          string `json:"type"`
					NetworkAccess bool   `json:"networkAccess"`
				} `json:"sandboxPolicy"`
				ApprovalPolicy string `json:"approvalPolicy"`
			}
			if e := json.Unmarshal(x.Params, &p); e != nil {
				t.Fatal(e)
			}
			want := "readOnly"
			if unlocked {
				want = "dangerFullAccess"
			}
			if p.SandboxPolicy.Type != want || (!unlocked && (!p.SandboxPolicy.NetworkAccess || p.ApprovalPolicy != "never")) {
				t.Fatalf("unlocked=%v: %+v", unlocked, p)
			}
		}
		if !found {
			t.Fatal("no turn")
		}
	}
}
