package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/e2e"
)

func TestForkHistoryClientQueryAndEncryptedFallback(t *testing.T) {
	for _, keys := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-sealer", true: "no-identity"}[keys], func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/v1/console/agents/copy/fork-history" || r.URL.Query().Get("limit") != "17" || r.URL.Query().Get("cursor") != "opaque+cursor" {
					t.Error(r.URL)
				}
				json.NewEncoder(w).Encode(api.ForkHistory{IsCopy: true, Messages: []api.Message{{ID: "encrypted", Body: e2e.Prefix + "not-plaintext"}, {ID: "plain", Body: "hello"}}})
			}))
			defer srv.Close()
			c, err := New(srv.URL, "token")
			if err != nil {
				t.Fatal(err)
			}
			if keys {
				c.Sealer = &Sealer{}
			}
			out, err := c.ForkHistory(context.Background(), "copy", 17, "opaque+cursor")
			if err != nil {
				t.Fatal(err)
			}
			m := out.Messages[0]
			if !m.E2E || m.Unreadable == "" || strings.Contains(m.Body, "not-plaintext") || out.Messages[1].Body != "hello" || calls != 1 {
				t.Fatal(out, calls)
			}
		})
	}
}
func TestForkHistoryOldHubHasNoFallback(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; http.Error(w, `{"error":"not_found"}`, 404) }))
	defer srv.Close()
	c, _ := New(srv.URL, "token")
	if _, err := c.ForkHistory(context.Background(), "copy", 0, ""); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}
