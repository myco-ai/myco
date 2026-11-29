package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestSessionRuntimeKeepsQuotaForOlderHub(t *testing.T) {
	q := &api.Quota{Source: "claude", At: time.Now().UTC(), Windows: []api.QuotaWindow{{Name: "five_hour", Used: .42}}}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/me":
			json.NewEncoder(w).Encode(api.Agent{Binding: api.Binding{Harness: "claude-cloud"}, Runtime: &api.Runtime{CLI: "claude-cloud", Quota: q}})
		case "/v1/me/runtime":
			var rt api.Runtime
			if err := json.NewDecoder(r.Body).Decode(&rt); err != nil {
				t.Error(err)
			}
			if rt.Account != "demo@example.com" || rt.Quota == nil || !rt.Quota.At.Equal(q.At) || len(rt.Quota.Windows) != 1 || rt.Quota.Windows[0].Used != .42 {
				t.Error("older Hub would lose its quota")
			}
			calls.Add(1)
			json.NewEncoder(w).Encode(map[string]any{})
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	c, err := client.New(server.URL, "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"CLAUDE_CODE_REMOTE_SESSION_ID": "demo", "CLAUDE_CODE_USER_EMAIL": "demo@example.com", "HOME": t.TempDir()}
	reportSessionRuntime(context.Background(), c, func(k string) string { return vars[k] })
	if calls.Load() != 1 {
		t.Fatal("missing legacy report")
	}
}

func TestSessionRuntimeNoOpWithPartiallyObservedMetadata(t *testing.T) {
	for _, mode := range []string{"observed-model", "unreadable-account", "account-only"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			prior := api.Runtime{CLI: "claude-cloud", Account: "demo@example.com", Model: "demo-model", ModelSource: "self", Effort: "high", EffortSource: "self"}
			vars := map[string]string{"CLAUDE_CODE_REMOTE_SESSION_ID": "demo", "CLAUDE_CODE_USER_EMAIL": "demo@example.com", "HOME": dir, "CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude")}
			if mode == "observed-model" {
				prior.ModelSource = "observed"
				prior.EffortSource = "app"
			}
			if mode == "unreadable-account" {
				delete(vars, "CLAUDE_CODE_USER_EMAIL")
				vars["CLAUDE_CODE_SESSION_ID"], vars["CLAUDE_EFFORT"] = "demo", "high"
				project := filepath.Join(vars["CLAUDE_CONFIG_DIR"], "projects", "demo")
				if err := os.MkdirAll(project, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(project, "demo.jsonl"), []byte(`{"type":"assistant","message":{"model":"demo-model"}}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var reports atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/me" {
					json.NewEncoder(w).Encode(api.Agent{Binding: api.Binding{Harness: "claude-cloud"}, Runtime: &prior})
					return
				}
				if r.URL.Path == "/v1/me/runtime" {
					reports.Add(1)
					json.NewEncoder(w).Encode(map[string]any{})
					return
				}
				t.Error("unexpected endpoint")
				w.WriteHeader(404)
			}))
			defer server.Close()
			c, err := client.New(server.URL, "fixture-token")
			if err != nil {
				t.Fatal(err)
			}
			reportSessionRuntime(context.Background(), c, func(k string) string { return vars[k] })
			if reports.Load() != 0 {
				t.Fatal("unchanged partially observed metadata caused a runtime write")
			}
		})
	}
}
