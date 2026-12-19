package cli

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/testutil"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHubConnectDryRunDoesNotReadCredentialsOrCreateState(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	dir := filepath.Join(t.TempDir(), "absent")
	h := &harnessT{t, map[string]string{}}
	code, out, e := h.run("hub", "connect", "enable", "--account-url", "https://account.example.com", "--account-token-file", "does-not-exist", "--state-dir", dir, "--no-start", "--dry-run")
	if code != ExitDryRun || !strings.Contains(out, "connect_enable") {
		t.Fatal(code, out, e)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("dry-run created state", err)
	}
	s, err := connecthost.NewState("https://account.example.com", "demo", 7777)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Save(dir); err != nil {
		t.Fatal(err)
	}
	code, out, e = h.run("hub", "connect", "disable", "--state-dir", dir, "--no-start", "--dry-run")
	if code != ExitDryRun || strings.Contains(out, s.PrivateKey) {
		t.Fatal(code, out, e)
	}
	code, out, e = h.run("hub", "connect", "enable", "--help")
	if code != 0 || !strings.Contains(out, "account-token-file") {
		t.Fatal(code, out, e)
	}
	code, out, e = h.run("schema", "hub", "connect", "enable")
	if code != 0 || !strings.Contains(out, "no-start") {
		t.Fatal(code, out, e)
	}
}

func TestHubConnectNamedPortPlan(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	h := &harnessT{t, map[string]string{}}
	code, out, e := h.run("hub", "connect", "enable", "--name", "work", "--account-url", "https://account.example.com", "--account-token-file", "absent", "--dry-run")
	var plan struct{ Port int }
	if code != ExitDryRun || json.Unmarshal([]byte(out), &plan) != nil || plan.Port < 7778 {
		t.Fatal(code, out, e)
	}
	code, _, e = h.run("hub", "connect", "enable", "--account-url", "https://account.example.com", "--account-token-file", "absent", "--port", "0", "--dry-run")
	if code != ExitUsage {
		t.Fatal(code, e)
	}
}

func TestHubConnectStatusReportsLocalConnectivityWhenAccountUnavailable(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	dir := t.TempDir()
	s, err := connecthost.NewState(server.URL, "demo", 7777)
	if err != nil {
		t.Fatal(err)
	}
	s.Enabled = true
	s.Host = api.ConnectHost{ID: s.ID, State: "ready", URL: "https://c-demo.example.com", Port: 7777}
	if err = s.Save(dir); err != nil {
		t.Fatal(err)
	}
	h := &harnessT{t, map[string]string{}}
	for _, tc := range []struct {
		state                                          string
		count                                          int
		protocol, fallback, diagnostic, stage, warning string
	}{
		{state: "disconnected", count: 0}, {state: "connected", count: 4},
		{state: "connecting", protocol: "http2", fallback: "quic_unavailable", stage: "switching_protocol", warning: "switched to HTTP/2 over TCP"},
		{state: "disconnected", protocol: "http2", fallback: "quic_unavailable", diagnostic: "http2_unreachable", stage: "edge", warning: "also failed"},
		{state: "connected", count: 4, protocol: "http2", fallback: "quic_unavailable", stage: "connected"},
	} {
		if err := connecthost.SaveReadiness(dir, api.ConnectReadiness{State: tc.state, ReadyConnections: tc.count, CheckedAt: time.Now(), Protocol: tc.protocol, ProtocolFallback: tc.fallback, Diagnostic: tc.diagnostic, Stage: tc.stage}); err != nil {
			t.Fatal(err)
		}
		code, out, stderr := h.run("hub", "connect", "status", "--state-dir", dir, "--no-start")
		var result struct {
			Readiness api.ConnectReadiness
			Warning   string
		}
		if code != 0 || json.Unmarshal([]byte(out), &result) != nil || result.Readiness.State != tc.state || result.Readiness.ReadyConnections != tc.count {
			t.Fatal(code, out, stderr)
		}
		if (tc.count == 0) != strings.Contains(result.Warning, "7844") {
			t.Fatal(result.Warning)
		}
		if tc.warning != "" && !strings.Contains(result.Warning, tc.warning) {
			t.Fatal("missing protocol warning", result.Warning)
		}
		if result.Readiness.Protocol != tc.protocol {
			t.Fatal("lost selected protocol")
		}
		if strings.Contains(out, s.PrivateKey) {
			t.Fatal("private key exposed")
		}
	}
}
