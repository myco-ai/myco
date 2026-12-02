package integration_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

func TestInboxWaitPreservesCloudAccountQuota(t *testing.T) {
	c := ctx(t)
	dir := t.TempDir()
	h := startHub(t, filepath.Join(dir, "hub.db"), app.DefaultMessagePolicy())
	var reports atomic.Int32
	var metadataOnly atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/v1/me/runtime" {
			reports.Add(1)
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if metadataOnly.Load() {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Error(err)
				}
				if _, present := fields["quota"]; present {
					t.Error("metadata report must omit quota, including null")
				}
			}
		}
		h.h.Handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	e := newCLI(t, h, filepath.Join(dir, "agent.yaml"))
	e.env["MYCO_HUB"], e.env["HOME"] = server.URL, dir
	e.env["CLAUDE_CONFIG_DIR"] = filepath.Join(dir, "claude")
	e.must(c, "agent", "register", "--name", "cloud-worker", "--harness", "claude-cloud", "--session-id", "demo-session")
	e.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "demo-session"
	e.env["CLAUDE_CODE_USER_EMAIL"] = "first@example.com"
	wait := func() {
		t.Helper()
		code, _, stderr := e.run(c, "inbox", "wait", "--timeout", "1ms")
		if code != 7 {
			t.Fatalf("wait: exit %d: %s", code, stderr)
		}
	}
	runtime := func() api.Runtime {
		t.Helper()
		var agent api.Agent
		if err := json.Unmarshal([]byte(e.must(c, "agent", "get")), &agent); err != nil {
			t.Fatal(err)
		}
		if agent.Runtime == nil {
			t.Fatal("missing runtime")
		}
		return *agent.Runtime
	}
	wait() // Account-only report, without an observable transcript model.
	now := time.Now().UTC()
	event := fmt.Sprintf(`{"created_at":%q,"rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.42,"status":"allowed","resetsAt":%d}}}}`, now.Format(time.RFC3339Nano), now.Add(time.Hour).Unix())
	quotaFile := filepath.Join(dir, "quota.json")
	if err := os.WriteFile(quotaFile, []byte(event), 0600); err != nil {
		t.Fatal(err)
	}
	e.must(c, "agent", "runtime", "quota", "--file", quotaFile)
	before := runtime()
	if before.Quota == nil || before.Quota.Status != "ok" || len(before.Quota.Windows) != 1 {
		t.Fatal("CLI quota report missing")
	}
	checkQuota := func() {
		t.Helper()
		rt := runtime()
		if rt.Quota == nil || rt.Quota.Status != "ok" || !rt.Quota.At.Equal(before.Quota.At) || len(rt.Quota.Windows) != 1 || rt.Quota.Windows[0].Used != .42 {
			t.Fatal("wait lost or rewrote the quota observation")
		}
	}
	reports.Store(0)
	metadataOnly.Store(true)
	wait()
	wait()
	checkQuota()
	if reports.Load() != 0 {
		t.Fatal("unchanged account-only session reported runtime again")
	}
	// A real metadata change must preserve quota without echoing the read projection.
	e.env["CLAUDE_CODE_SESSION_ID"], e.env["CLAUDE_EFFORT"] = "demo-session", "high"
	wait()
	if reports.Load() != 1 {
		t.Fatal("changed effort was not reported once")
	}
	checkQuota()
	wait()
	if reports.Load() != 1 {
		t.Fatal("unchanged session reported runtime again")
	}
	// Real identity changes are decided by the Hub, using its stored identity.
	e.env["CLAUDE_CODE_USER_EMAIL"] = "second@example.com"
	wait()
	changed := runtime()
	if changed.Account != "second@example.com" || changed.Quota != nil {
		t.Fatal("account change retained the previous quota")
	}
	wait()
	if reports.Load() != 2 {
		t.Fatal("unchanged new account reported runtime again")
	}
}
