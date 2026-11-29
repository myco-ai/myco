package cli

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
