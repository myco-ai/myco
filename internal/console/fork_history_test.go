package console_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/e2e"
)

func TestForkHistoryLocalProxyForwardsAndMarksUnreadable(t *testing.T) {
	r := newRig(t)
	u, _ := url.Parse(r.hubURL)
	proxy := httputil.NewSingleHostReverseProxy(u)
	calls := 0
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/console/agents/copy/fork-history" {
			calls++
			if req.URL.Query().Get("limit") != "13" || req.URL.Query().Get("cursor") != "opaque+cursor" {
				t.Error(req.URL)
			}
			json.NewEncoder(w).Encode(api.ForkHistory{IsCopy: true, Messages: []api.Message{{ID: "sealed", From: "source", To: "@console:viewer", Body: e2e.Prefix + "ciphertext-not-markdown"}, {ID: "plain", Body: "readable history"}}})
			return
		}
		proxy.ServeHTTP(w, req)
	}))
	defer fake.Close()
	code, out, raw := r.do("POST", "/app/hubs", map[string]string{"name": "test", "url": fake.URL, "token": r.consoleToken("viewer")})
	if code != 201 {
		t.Fatalf("%d %s", code, raw)
	}
	id := out["id"].(string)
	code, _, raw = r.do("GET", "/app/hubs/"+id+"/agents/copy/fork-history?limit=13&cursor=opaque%2Bcursor", nil)
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	var history api.ForkHistory
	if err := json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || history.Messages[0].Unreadable == "" || strings.Contains(history.Messages[0].Body, "ciphertext-not-markdown") || history.Messages[1].Body != "readable history" {
		t.Fatal(calls, string(raw))
	}
}
