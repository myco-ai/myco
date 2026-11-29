package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
