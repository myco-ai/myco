package integration_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
)

type cloudQuotaClock struct{ at atomic.Int64 }

func (c *cloudQuotaClock) Now() time.Time { return time.Unix(0, c.at.Load()).UTC() }

func TestCloudQuotaStdinUpdatesAccountPeersAndSurvivesInboxWait(t *testing.T) {
	c := ctx(t)
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	clock := &cloudQuotaClock{}
	clock.at.Store(now.UnixNano())
	h := startHubWithClock(t, filepath.Join(dir, "hub.db"), app.DefaultMessagePolicy(), clock)
	agents := []*cliEnv{}
	for _, name := range []string{"cloud-one", "cloud-two"} {
		e := newCLI(t, h, filepath.Join(dir, name, "agent.yaml"))
		e.env["HOME"] = filepath.Join(dir, name)
		e.env["CLAUDE_CONFIG_DIR"] = filepath.Join(dir, name, "claude")
		e.must(c, "agent", "register", "--name", name, "--harness", "claude-cloud", "--session-id", name)
		e.env["CLAUDE_CODE_REMOTE_SESSION_ID"], e.env["CLAUDE_CODE_USER_EMAIL"] = name, "demo@example.com"
		agents = append(agents, e)
	}
	wait := func(e *cliEnv) {
		t.Helper()
		code, _, err := e.run(c, "inbox", "wait", "--timeout", "1ms")
		if code != 7 {
			t.Fatalf("wait exit %d: %s", code, err)
		}
	}
	get := func(e *cliEnv) *api.Quota {
		t.Helper()
		var a api.Agent
		if err := json.Unmarshal([]byte(e.must(c, "agent", "get")), &a); err != nil {
			t.Fatal(err)
		}
		if a.Runtime == nil {
			t.Fatal("missing runtime")
		}
		return a.Runtime.Quota
	}
	for _, e := range agents {
		wait(e)
	}
	upload := func(e *cliEnv, at time.Time, used float64) {
		t.Helper()
		event := fmt.Sprintf(`{"created_at":%q,"rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.2,"status":"allowed","resetsAt":%d},"seven_day":{"utilization":%g,"status":"allowed_warning","resetsAt":%d}}}}`, at.Format(time.RFC3339Nano), now.Add(5*time.Hour).Unix(), used, now.Add(48*time.Hour).Unix())
		var out, errb bytes.Buffer
		code := cli.Run(c, []string{"agent", "runtime", "quota", "--file", "-"}, strings.NewReader(event), &out, &errb, func(k string) string { return e.env[k] }, false)
		if code != 0 {
			t.Fatalf("quota stdin exit %d: %s", code, errb.String())
		}
		if strings.Contains(out.String(), "demo@example.com") || strings.Contains(out.String(), "account_key") {
			t.Fatal("quota command exposed identity")
		}
	}
	upload(agents[1], now.Add(-3*time.Minute), .86)
	report := func(at time.Time, used float64) {
		t.Helper()
		e := agents[0]
		upload(e, at, used)
		own, peer := get(e), get(agents[1])
		if own == nil || peer == nil || !own.At.Equal(at) || !peer.At.Equal(at) || !reflect.DeepEqual(own.Windows, peer.Windows) || !peer.Shared {
			t.Fatal("stdin report did not propagate current windows/timestamp to account peer")
		}
		wait(e)
		wait(agents[1])
		after := get(agents[1])
		if after == nil || !after.At.Equal(at) || !reflect.DeepEqual(peer.Windows, after.Windows) {
			t.Fatal("inbox wait lost shared quota")
		}
	}
	report(now.Add(-2*time.Minute), .86)
	report(now.Add(-time.Minute), .91)
	// Past the freshness lease, keep the latest reference observation consistently,
	// but never make an expired shared sample usable again.
	clock.at.Store(now.Add(2 * time.Hour).UnixNano())
	own, peer := get(agents[0]), get(agents[1])
	if own == nil || peer == nil || !own.At.Equal(peer.At) || !reflect.DeepEqual(own.Windows, peer.Windows) {
		t.Fatal("expired account snapshot reverted to an older agent observation")
	}
	if own.Status != "unknown" || peer.Status != "unknown" {
		t.Fatal("expired shared quota became usable")
	}
}
