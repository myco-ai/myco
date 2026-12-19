package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runcontext"
	"io"
)

func TestReusedEnvironmentBindsSecondTaskAndRejectsStaleGrants(t *testing.T) {
	if !runcontext.OriginSupported {
		t.Skip("cross-task defaults disabled on this platform")
	}
	var mu sync.Mutex
	var requests []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{} // GET capability checks have no JSON request body.
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["path"], body["method"] = r.URL.Path, r.Method
		mu.Lock()
		requests = append(requests, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/messages" {
			_, _ = w.Write([]byte(`{"message":{"id":"msg_sent","status":"queued"}}`))
		} else {
			_, _ = w.Write([]byte(`{"id":"fixture","state":"active"}`))
		}
	}))
	defer srv.Close()
	store, err := runcontext.New(filepath.Join(t.TempDir(), "runner.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a, err := store.Publish(t.Context(), "same-session", runcontext.Data{Message: "msg_first", Thread: "msg_thread", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runcontext.BindProcess(os.Getpid(), a.Environment()); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MYCO_HUB": srv.URL, "MYCO_TOKEN": "fixture-token", "MYCO_AGENT": "fixture", "MYCO_CONFIG": filepath.Join(t.TempDir(), "profile.yaml")}
	for _, kv := range a.Environment() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	h := &harnessT{t, env}
	for _, id := range []string{"msg_first", "msg_second"} {
		if id == "msg_second" {
			_ = a.End()
			_, err = store.Publish(t.Context(), "same-session", runcontext.Data{Message: id, Thread: "msg_thread", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
		}
		// Both calls inherit exactly the same environment from the warm process.
		for _, args := range [][]string{
			{"message", "send", "--to", "peer", "--body", "fixture"},
			{"goal", "report", "--id", "goal_fixture", "--summary", "progress", "--progressed"},
			{"action", "grant", "request", "--machine", "machine_fixture", "--permission", "remote.desktop.view", "--reason", "fixture"},
			{"action", "grant", "request", "--machine", "machine_fixture", "--permission", "remote.desktop.view", "--reason", "fixture", "--task", runcontext.Sentinel},
		} {
			if code, _, errout := h.run(args...); code != 0 {
				t.Fatalf("%s code=%d %s", args[0], code, errout)
			}
		}
		mu.Lock()
		// Bindings belong to mutations; retain discovery GETs in requests so
		// the stale-authorization assertion below still rejects ANY HTTP call.
		var got []map[string]any
		for _, request := range requests {
			if request["method"] == http.MethodPost {
				got = append(got, request)
			}
		}
		got = got[len(got)-4:]
		mu.Unlock()
		if got[0]["parent_id"] != id || got[1]["message"] != id || got[2]["message_id"] != id || got[3]["message_id"] != id {
			t.Fatalf("wrong binding: %+v", got)
		}
	}
	mu.Lock()
	count := len(requests)
	mu.Unlock()
	for _, args := range [][]string{
		{"goal", "report", "--id", "goal_fixture", "--message", "msg_first", "--summary", "-h", "--progressed"},
		{"action", "grant", "request", "--machine", "machine_fixture", "--permission", "remote.desktop.view", "--reason", "stale", "--task", "msg_first"},
	} {
		if code, _, _ := h.run(args...); code != ExitPermission {
			t.Fatal("stale explicit task accepted")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != count {
		t.Fatal("stale authorization reached the Hub")
	}
}

func TestOldCLIInvocationCannotDispatchAfterGenerationChanges(t *testing.T) {
	if !runcontext.OriginSupported {
		t.Skip("cross-task defaults disabled on this platform")
	}
	store, err := runcontext.New(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a, _ := store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_first", Type: "task"})
	if err := runcontext.BindProcess(os.Getpid(), a.Environment()); err != nil {
		t.Fatal(err)
	}
	snap, _, err := runcontext.Resolve(func(k string) string { return runcontext.EnvValue(a.Environment(), k) })
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_second", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	c, _ := client.New(srv.URL, "fixture-token")
	_, err = c.RequestActionGrant(runcontext.WithSnapshot(context.Background(), snap), api.ActionGrantRequest{}, false)
	if err == nil || called {
		t.Fatal("old invocation dispatched after context switched")
	}
}

func TestContextFailureStillWritesUpgradeReceipt(t *testing.T) {
	dir := t.TempDir()
	receipt := filepath.Join(dir, "receipt.json")
	h := &harnessT{t, map[string]string{runcontext.PathEnv: filepath.Join(dir, "missing.json"), runcontext.BindingEnv: "fixture", "MYCO_MESSAGE_ID": "msg_stale"}}
	if code, _, _ := h.run("upgrade", "--result-file", receipt); code != ExitPermission {
		t.Fatal("invalid context did not fail closed")
	}
	b, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal("context error bypassed the upgrade receipt", err)
	}
	var r struct {
		State string `json:"state"`
	}
	if json.Unmarshal(b, &r) != nil || r.State != "failed" {
		t.Fatal("missing failed receipt")
	}
}

func TestPinnedCLIUsesInstallationForLifecycleCommands(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "installed-myco")
	store, err := runcontext.New(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	turn, err := store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_current", Type: "task"}, source)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, kv := range turn.Environment() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
		t.Setenv(k, v)
	}
	get := func(k string) string { return env[k] }
	if got, err := runcontext.Executable(get); err != nil || got != source {
		t.Fatal("lifecycle path points to the pinned copy", got, err)
	}
	if got, err := upgradeTarget(get); err != nil || got != source {
		t.Fatal("upgrade targets the pinned copy", got, err)
	}
	if command := statusLineCommandLine(); !strings.Contains(command, source) {
		t.Fatal("persistent status line points to the pinned copy")
	}
	env[EnvUpgradeTarget] = filepath.Join(dir, "explicit-target")
	if got, err := upgradeTarget(get); err != nil || got != env[EnvUpgradeTarget] {
		t.Fatal("explicit packaging target was lost")
	}
}

func TestHelpValuesCannotBypassContextBinding(t *testing.T) {
	for _, args := range [][]string{
		{"goal", "report", "--id", "goal_fixture", "--summary", "-h", "--progressed"},
		{"message", "reply", "--body", "--help"},
	} {
		h := &harnessT{t, map[string]string{runcontext.PathEnv: filepath.Join(t.TempDir(), "missing"), runcontext.BindingEnv: "fixture", "MYCO_MESSAGE_ID": runcontext.Sentinel}}
		if code, _, errout := h.run(args...); code != ExitPermission || !strings.Contains(errout, "run_context_invalid") {
			t.Fatal("help-looking value bypassed binding", code, errout)
		}
	}
	h := &harnessT{t, map[string]string{runcontext.PathEnv: filepath.Join(t.TempDir(), "missing"), runcontext.BindingEnv: "fixture"}}
	if code, _, _ := h.run("message", "reply", "--help"); code != 0 {
		t.Fatal("parsed help should not require active context")
	}
}

func TestExplicitBackgroundTaskKeepsAgentCredentialIsolation(t *testing.T) {
	var auth, parent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		parent = r.Header.Get("X-Myco-Parent-Message")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	hubdir := filepath.Join(dir, "hub")
	if err := os.Mkdir(hubdir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hubdir, "hub.env"), []byte("MYCO_ADMIN_TOKEN=fixture-owner-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := map[string]string{runcontext.PathEnv: filepath.Join(dir, "missing"), runcontext.BindingEnv: "fixture", "MYCO_MESSAGE_ID": runcontext.Sentinel, "MYCO_THREAD_ID": runcontext.Sentinel, "MYCO_AGENT": "fixture"}
	cmd, values, pos, err := cmdkit.Resolve(Root(), []string{"message", "reply", "--id", "msg_first", "--body", "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, get, ok := prepareCLIContext(t.Context(), cmd, values, func(k string) string { return raw[k] }, io.Discard)
	if !ok {
		t.Fatal("explicit task rejected")
	}
	if get("MYCO_MESSAGE_ID") == "" || !explicitTaskContext(ctx) {
		t.Fatal("background agent lost runner identity")
	}
	if err := resolveContextFlags(ctx, cmd, values, get); err != nil {
		t.Fatal(err)
	}
	inv := cmdkit.NewInvocation(ctx, cmd, values, pos, strings.NewReader(""), io.Discard, io.Discard, get)
	e := &env{in: inv, p: &Printer{Out: io.Discard, Err: io.Discard}, cfg: &config.Config{Hub: srv.URL, Token: "fixture-agent-token", Agent: "fixture"}, cfgPath: filepath.Join(dir, "agent.yaml"), defaultPath: filepath.Join(dir, "config.yaml"), explicitConfig: true}
	c, err := e.adminClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer fixture-agent-token" || parent != "" || c.ParentMessage != "" {
		t.Fatal("background invocation borrowed owner credentials or routing defaults", auth, parent, c.ParentMessage)
	}
	e.cfg.Token = ""
	if _, err := e.adminClient(); err == nil {
		t.Fatal("missing agent credentials fell back to local owner credentials")
	}

}

func TestUsageErrorsPrecedeContextBinding(t *testing.T) {
	h := &harnessT{t, map[string]string{runcontext.PathEnv: filepath.Join(t.TempDir(), "missing"), runcontext.BindingEnv: "fixture", "MYCO_MESSAGE_ID": runcontext.Sentinel}}
	for _, args := range [][]string{{"message", "reply", "--bad-flag"}, {"message", "reply", "--body"}} {
		code, _, out := h.run(args...)
		if code != ExitUsage || strings.Contains(out, "run_context_") {
			t.Fatal("context masked usage error", code, out)
		}
	}
}
func TestCLIDoesNotAdvertiseAncestryBridge(t *testing.T) {
	h := &harnessT{t, map[string]string{}}
	code, out, errout := h.run("runner", "context", "capabilities")
	if code != 0 || !strings.Contains(out, `"run_context_protocol":0`) {
		t.Fatal(code, out, errout)
	}
}
