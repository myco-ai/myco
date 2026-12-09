package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

// A runner may itself have an enrollment, join or administrator token in
// its environment (a cloud session, a service). The agent CLIs it runs
// get their own profile and token and none of those: the CLI's
// environment is the runner's with the agent's variables after it, and
// the last value of a variable wins.
func TestAgentCLIsGetOnlyTheirOwnCredentials(t *testing.T) {
	inherited := map[string]string{
		"MYCO_ENROLL_TOKEN": "inherited-enroll-secret",
		"MYCO_ADMIN_TOKEN":  "inherited-admin-secret",
		"MYCO_JOIN_TOKEN":   "inherited-join-secret",
		"MYCO_INVITE_CODE":  "inherited-invite-secret",
		"MYCO_TOKEN":        "machine-node-secret",
		"MYCO_CONFIG":       "/home/u/.myco/agents/box-machine.yaml",
	}
	for k, v := range inherited {
		t.Setenv(k, v)
	}
	got := map[string]string{}
	for _, kv := range append(os.Environ(), agentRunEnv("/home/u/.myco/agents/docs.yaml", "https://hub.test", "docs-token")...) {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	if got["MYCO_TOKEN"] != "docs-token" || got["MYCO_CONFIG"] != "/home/u/.myco/agents/docs.yaml" || got["MYCO_HUB"] != "https://hub.test" {
		t.Fatalf("the agent's own identity: token set=%v config=%q hub=%q", got["MYCO_TOKEN"] == "docs-token", got["MYCO_CONFIG"], got["MYCO_HUB"])
	}
	for _, k := range []string{"MYCO_ENROLL_TOKEN", "MYCO_ADMIN_TOKEN", "MYCO_JOIN_TOKEN", "MYCO_INVITE_CODE"} {
		if got[k] != "" {
			t.Errorf("%s from the runner's environment reaches the agent", k)
		}
	}
}

// A provider applied before owners were recorded is taken as the current
// owner's; one applied while the agent had no owner is removed once it
// gets one.
func TestProviderOwnerRecordedAndChecked(t *testing.T) {
	home := t.TempDir()
	owner := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"a1","name":"docs","owner_id":%q}`, owner)
	}))
	defer srv.Close()
	c, _ := client.New(srv.URL, "docs-token")
	ctx := context.Background()
	path := config.ProfilePath(filepath.Join(home, "config.yaml"), "docs")
	env := agentEnvFile(path)
	_ = os.MkdirAll(filepath.Dir(env), 0o700)
	write := func() {
		t.Helper()
		if err := os.WriteFile(env, []byte("ANTHROPIC_API_KEY=old-key\nHTTPS_PROXY=http://proxy.test\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keyLeft := func() bool {
		b, _ := os.ReadFile(env)
		return strings.Contains(string(b), "old-key")
	}
	// Applied before this version, owned by mem_a: kept, and now recorded.
	write()
	_ = config.Save(path, &config.Config{Agent: "docs", Harness: "claude", Runner: config.Runner{EnvFile: env, ProviderApplied: "pe-1"}})
	owner = "mem_a"
	cfg, _ := config.Load(path)
	if err := providerOwnerCurrent(ctx, c, path, cfg); err != nil || !keyLeft() {
		t.Fatalf("legacy provider: %v, kept=%v", err, keyLeft())
	}
	if cfg, _ = config.Load(path); cfg.Runner.ProviderOwner != "mem_a" {
		t.Fatalf("recorded %q", cfg.Runner.ProviderOwner)
	}
	// Applied while it had no owner, then given to someone: removed.
	write()
	_ = config.Save(path, &config.Config{Agent: "docs", Harness: "claude", Runner: config.Runner{EnvFile: env, ProviderApplied: "pe-2", ProviderOwner: providerOwnerKey("")}})
	owner = ""
	cfg, _ = config.Load(path)
	if err := providerOwnerCurrent(ctx, c, path, cfg); err != nil || !keyLeft() {
		t.Fatalf("still no owner: %v, kept=%v", err, keyLeft())
	}
	owner = "mem_b"
	if err := providerOwnerCurrent(ctx, c, path, cfg); err != nil || keyLeft() {
		t.Fatalf("given an owner: %v, kept=%v", err, keyLeft())
	}
	if b, _ := os.ReadFile(env); !strings.Contains(string(b), "HTTPS_PROXY") {
		t.Fatal("the computer's other settings were removed")
	}
}
