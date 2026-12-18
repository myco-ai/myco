package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/domain"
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
	for _, format := range []string{"json", "text"} {
		code, statusOut, stderr := h.run("notify", "call", "status", "--id", call.ID, "--format", format)
		if code != 0 || !strings.Contains(statusOut, "failed") || !strings.Contains(statusOut, "disabled") || !strings.Contains(statusOut, call.ID) {
			t.Fatalf("status %s: %d %s %s", format, code, statusOut, stderr)
		}
		if format == "json" {
			var status api.CallStatus
			if json.Unmarshal([]byte(statusOut), &status) != nil || status.Outcome != "failed" || status.OutcomeAt.IsZero() {
				t.Fatal("status lacks outcome and time", statusOut)
			}
		}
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

func TestNotifyCallStatusOldHubAndMissingCall(t *testing.T) {
	for _, routeMissing := range []bool{true, false} {
		t.Run(map[bool]string{true: "old-hub", false: "missing-call"}[routeMissing], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/notify/calls/call-example" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(404)
				message := "call not found for this agent"
				if routeMissing {
					message = "no route for GET /v1/notify/calls/call-example"
				}
				json.NewEncoder(w).Encode(map[string]string{"error": "not_found", "message": message})
			}))
			defer server.Close()
			h := &harnessT{t, map[string]string{"MYCO_HUB": server.URL, "MYCO_TOKEN": "fixture", "MYCO_AGENT": "worker", "MYCO_CONFIG": filepath.Join(t.TempDir(), "profile")}}
			code, _, stderr := h.run("notify", "call", "status", "--id", "call-example")
			if code == 0 {
				t.Fatal("missing route/call succeeded")
			}
			if routeMissing && (!strings.Contains(stderr, "upgrade") || !strings.Contains(stderr, "unsupported")) {
				t.Fatal(stderr)
			}
			if !routeMissing && (!strings.Contains(stderr, "not_found") || strings.Contains(stderr, "unsupported")) {
				t.Fatal(stderr)
			}
		})
	}
}

func TestNotifyCallQuietHoursExplainsNoDialAndLocalTime(t *testing.T) {
	until := time.Date(2026, 12, 18, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/notify/call" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(api.Call{ID: "call-quiet", State: "failed", Detail: "quiet_hours", QuietUntil: until, QuietZone: "Asia/Shanghai"})
	}))
	defer server.Close()
	h := &harnessT{t, map[string]string{"MYCO_HUB": server.URL, "MYCO_TOKEN": "fixture", "MYCO_AGENT": "worker", "MYCO_MESSAGE_ID": "task-quiet", "MYCO_CONFIG": filepath.Join(t.TempDir(), "profile")}}
	for _, format := range []string{"json", "text"} {
		code, out, stderr := h.run("notify", "call", "--reason", "Please review", "--format", format)
		if code != 0 || !strings.Contains(out, "call not placed") || !strings.Contains(out, "2026-12-18T08:00:00+08:00") || !strings.Contains(out, "Asia/Shanghai") {
			t.Fatalf("format %s: %d %s %s", format, code, out, stderr)
		}
		if format == "json" {
			var d map[string]any
			if json.Unmarshal([]byte(out), &d) != nil || d["state"] != "failed" || d["detail"] != "quiet_hours" || d["summary"] == nil {
				t.Fatal(out)
			}
		}
	}
}

func TestNotifyPolicyDelegatedEditsOnlyQuietHours(t *testing.T) {
	ctx := t.Context()
	base := newHub(t)
	admin, _ := client.New(base, "admin-token-123456")
	reg, err := admin.Register(ctx, api.RegisterRequest{Name: "quiet-editor"}, false)
	if err != nil {
		t.Fatal(err)
	}
	token, err := admin.CreateConsoleToken(ctx, "ios-owner")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := client.New(base, token.Token)
	h := &harnessT{t, map[string]string{"MYCO_HUB": base, "MYCO_TOKEN": reg.Token, "MYCO_AGENT": "quiet-editor", "MYCO_CONFIG": filepath.Join(t.TempDir(), "profile")}}
	if code, _, stderr := h.run("notify", "policy", "set", "--quiet-hours", "off"); code != ExitPermission {
		t.Fatalf("default permission %d %s", code, stderr)
	}
	p, err := owner.CallPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.QuietEditors = []domain.CallQuietEditor{{Agent: "quiet-editor"}}
	p.Zone = "Asia/Shanghai"
	p.DailyLimit = 10
	if _, err = owner.SetCallPolicy(ctx, *p); err != nil {
		t.Fatal(err)
	}
	for _, bounds := range []string{"23:00-07:00", "off"} {
		code, out, stderr := h.run("notify", "policy", "set", "--quiet-hours", bounds)
		if code != 0 {
			t.Fatalf("%s: %d %s %s", bounds, code, out, stderr)
		}
		p, err = owner.CallPolicy(ctx)
		if err != nil || p.DailyLimit != 10 || p.Zone != "Asia/Shanghai" || p.Enabled || len(p.Grants) != 0 {
			t.Fatalf("broader fields changed %+v %v", p, err)
		}
		if bounds == "off" && p.QuietFrom != p.QuietTo || bounds != "off" && (p.QuietFrom != 1380 || p.QuietTo != 420) {
			t.Fatal(p)
		}
	}
	old := p.Version
	if code, _, stderr := h.run("notify", "policy", "set", "--quiet-hours", "23:00-07:00", "--dry-run"); code != ExitDryRun {
		t.Fatalf("dry %d %s", code, stderr)
	}
	p, _ = owner.CallPolicy(ctx)
	if p.Version != old {
		t.Fatal("dry wrote")
	}
	for _, args := range [][]string{{"--quiet-hours", "25:00-07:00"}, {"--quiet-hours", "off", "--daily-limit", "100"}, {"--quiet-hours", "off", "--zone", "UTC"}} {
		if code, _, _ := h.run(append([]string{"notify", "policy", "set"}, args...)...); code != ExitUsage {
			t.Fatalf("invalid args accepted: %v", args)
		}
	}
}
