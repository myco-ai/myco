package cli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestNotifyCallUsesCurrentTaskAndCannotChooseRecipient(t *testing.T) {
	base := newHub(t)
	ctx := t.Context()
	owner, e := client.New(base, "admin-token-123456")
	if e != nil {
		t.Fatal(e)
	}
	reg, e := owner.Register(ctx, api.RegisterRequest{Name: "call-worker"}, false)
	if e != nil {
		t.Fatal(e)
	}
	sent, e := owner.ConsoleSend(ctx, api.SendRequest{To: "call-worker", Body: "Review this task"})
	if e != nil {
		t.Fatal(e)
	}
	h := &harnessT{t, map[string]string{"MYCO_HUB": base, "MYCO_TOKEN": reg.Token, "MYCO_AGENT": "call-worker", "MYCO_MESSAGE_ID": sent.Message.ID, "MYCO_CONFIG": filepath.Join(t.TempDir(), "profile.yaml")}}
	code, out, errout := h.run("notify", "call", "--reason", "A decision needs your attention", "--urgency", "urgent")
	if code != 0 {
		t.Fatalf("call: %d %s", code, errout)
	}
	var call api.Call
	if e = json.Unmarshal([]byte(out), &call); e != nil {
		t.Fatal(e)
	}
	if call.TaskID != sent.Message.ID || call.Urgency != "normal" || call.State != "failed" || call.Detail != "disabled" {
		t.Fatalf("wrong task/consent: %+v", call)
	}
	code, out, errout = h.run("notify", "call", "--channel", "phone", "--reason", "A decision needs your attention")
	if code != 0 || json.Unmarshal([]byte(out), &call) != nil || call.Channel != "phone" || call.Detail != "channel_not_configured" {
		t.Fatalf("phone: %d %s", code, errout)
	}
	before, _ := owner.Calls(ctx)
	code, _, errout = h.run("notify", "call", "--reason", "Preview only", "--dry-run")
	if code != ExitDryRun {
		t.Fatalf("dry run: %d %s", code, errout)
	}
	after, _ := owner.Calls(ctx)
	if len(before.Calls) != len(after.Calls) {
		t.Fatal("dry run wrote a call")
	}
	for _, flag := range []string{"--number", "--recipient"} {
		if code, _, _ := h.run("notify", "call", "--reason", "Test", flag, "someone-else"); code != ExitUsage {
			t.Fatal("caller selected a recipient", flag, code)
		}
	}
}
