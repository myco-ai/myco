package cli

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestWakeCLIValidationUnsupportedAndSchema(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": s.URL, "MYCO_TOKEN": "test-token"}}
	for _, args := range [][]string{{"wake", "list"}, {"wake", "show", "wak_example"}, {"wake", "pause", "wak_example"}, {"wake", "add", "--in", "1m", "--note", "Check"}} {
		code, _, err := h.run(args...)
		if code != ExitUsage || !strings.Contains(err, "unsupported") {
			t.Fatalf("%v: %d %s", args, code, err)
		}
	}
	for _, args := range [][]string{{"wake", "show"}, {"wake", "add", "--note", "Check"}, {"wake", "add", "--in", "1s", "--note", "Check"}, {"wake", "add", "--in", "1m", "--at", "2030-01-01T00:00:00Z", "--note", "Check"}, {"wake", "add", "--in", "1m", "--note", "Check", "--to", "other"}} {
		code, _, err := h.run(args...)
		if code != ExitUsage {
			t.Fatalf("%v: %d %s", args, code, err)
		}
	}
	code, out, err := h.run("schema", "--all")
	if code != ExitOK || !strings.Contains(out, "wake add") || !strings.Contains(out, "wake run") {
		t.Fatalf("schema %d %s", code, err)
	}
}

func TestWakeCLICommandFlagsAndDryRun(t *testing.T) {
	var got api.WakeInput
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/wakes" || r.Method != "POST" || r.URL.Query().Get("dry_run") != "true" {
			t.Errorf("request: %s %s", r.Method, r.URL)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.WakeResult{Status: "dry_run"})
	}))
	defer server.Close()
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": server.URL, "MYCO_TOKEN": "test-token"}}
	code, _, stderr := h.run("wake", "add", "--cmd", "echo ready", "--every", "1m", "--cooldown", "0s", "--each-match", "--note", "Check", "--dry-run")
	if code != ExitDryRun {
		t.Fatalf("command: %d %s", code, stderr)
	}
	if got.Command != "echo ready" || got.EverySec != 60 || got.CooldownSec == nil || *got.CooldownSec != 0 || !got.EachMatch {
		t.Fatalf("flags: %+v", got)
	}
	for _, args := range [][]string{
		{"wake", "add", "--cmd", "echo ready", "--note", "Check"},
		{"wake", "add", "--cmd", "echo ready", "--every", "59s", "--note", "Check"},
		{"wake", "add", "--cmd", "echo ready", "--every", "1m", "--cooldown", "-1s", "--note", "Check"},
		{"wake", "add", "--cron", "0 * * * *", "--every", "1m", "--note", "Check"},
	} {
		if code, _, err := h.run(args...); code != ExitUsage {
			t.Fatalf("invalid %v: %d %s", args, code, err)
		}
	}
	code, schema, stderr := h.run("schema", "--all")
	if code != ExitOK || !strings.Contains(schema, "each-match") || !strings.Contains(schema, "cooldown") {
		t.Fatalf("schema %d %s", code, stderr)
	}
}
