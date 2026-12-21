package console_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestExchangeCursorConsoleProxy(t *testing.T) {
	r := newRig(t)
	var legacy atomic.Bool
	target, _ := url.Parse(r.hubURL)
	forward := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/console/exchanges" {
			forward.ServeHTTP(w, req)
			return
		}
		q := req.URL.Query()
		if q.Get("a") != "a" || q.Get("b") != "b" || q.Get("updated_since") != "1000" || q.Get("cursor") != "opaque-position" {
			t.Errorf("query lost: %v", q)
		}
		out := api.Exchange{Messages: []api.Message{}, Since: 1000, More: true, NextCursor: "next-position", CursorVersion: 1}
		if legacy.Load() {
			out.CursorVersion = 0
			out.NextCursor = ""
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	code, hub, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": srv.URL, "token": r.consoleToken("cursor-app")})
	if code != 201 {
		t.Fatalf("add: %d %s", code, raw)
	}
	path := "/app/hubs/" + hub["id"].(string) + "/exchanges?a=a&b=b&updated_since=1000&cursor=opaque-position"
	code, out, raw := r.do("GET", path, nil)
	if code != 200 || out["next_cursor"] != "next-position" || out["cursor_version"] != float64(1) {
		t.Fatalf("pagination lost: %d %s", code, raw)
	}
	legacy.Store(true)
	code, out, raw = r.do("GET", path, nil)
	if code != 409 || out["error"] != "upgrade_required" {
		t.Fatalf("old hub: %d %s", code, raw)
	}
}
