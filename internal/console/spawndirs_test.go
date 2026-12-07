package console_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/console"
)

// The folders agents may start in are the computer's own: the App changes
// them here, over SSH/WSL, or through the computer's machine node.
func TestMachineDirsHereRemoteAndElsewhere(t *testing.T) {
	r := newRig(t)
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".myco"), 0o700)
	os.MkdirAll(filepath.Join(home, "code", "acme"), 0o700)
	os.WriteFile(filepath.Join(home, ".myco", "machine.yaml"), []byte("hub: https://h.example\nspawn:\n  dirs: [\"~/code/demo-team\"]\n"), 0o600)
	var script string
	remote := func(ctx context.Context, name string, args []string, stdin string, line func(string)) (string, int, error) {
		script = stdin
		if strings.Contains(stdin, "'~/old'") {
			return `{"error":"invalid_usage","message":"unknown command \"dirs\" for myco machine"}`, 2, nil
		}
		for _, l := range strings.Split("{\n  \"changed\": true,\n  \"dirs\": [\"~/code/demo-team\", \"~/code/acme\"]\n}", "\n") {
			line(l)
		}
		return "", 0, nil
	}
	b := &console.Backend{Store: console.NewStore(filepath.Join(t.TempDir(), "hubs.json")), Secrets: r.secrets, Timeout: 3 * time.Second,
		Local: &console.Local{Home: home, Remote: remote}}
	r.app = httptest.NewServer(b.Handler())
	t.Cleanup(r.app.Close)
	_, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("t")})
	id := m["id"].(string)

	// This computer: machine.yaml here.
	code, m, _ := r.do("POST", "/app/hubs/"+id+"/machines/mach_here/dirs", map[string]any{"add": []string{"~/code/acme"}, "here": true})
	if code != 200 || m["via"] != "here" || m["changed"] != true {
		t.Fatalf("here: %d %v", code, m)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".myco", "machine.yaml")); !strings.Contains(string(b), "~/code/acme") {
		t.Fatalf("machine.yaml: %s", b)
	}
	if code, m, _ := r.do("POST", "/app/hubs/"+id+"/machines/mach_here/dirs", map[string]any{"add": []string{"~/nowhere"}, "here": true}); code != 404 {
		t.Fatalf("a folder that is not there: %d %v", code, m)
	}
	// An unknown computer cannot receive a node request.
	code, m, _ = r.do("POST", "/app/hubs/"+id+"/machines/mach_far/dirs", map[string]any{"add": []string{"~/code/acme"}})
	if code != 404 || m["error"] != "not_found" {
		t.Fatalf("elsewhere: %d %v", code, m)
	}
	// One it reaches into WSL: it runs myco machine dirs there.
	if code, _, _ := r.do("PUT", "/app/hubs/"+id+"/machines/mach_wsl/reach", map[string]any{"via": "wsl", "target": "Ubuntu"}); code != 200 {
		t.Fatalf("reach: %d", code)
	}
	code, m, _ = r.do("POST", "/app/hubs/"+id+"/machines/mach_wsl/dirs", map[string]any{"add": []string{"~/code/acme"}})
	if code != 200 || m["via"] != "wsl" || len(m["dirs"].([]any)) != 2 || !strings.Contains(script, "machine dirs --add '~/code/acme'") {
		t.Fatalf("wsl: %d %v\n%s", code, m, script)
	}
	// Its myco is too old for that: say to upgrade it.
	if code, m, _ := r.do("POST", "/app/hubs/"+id+"/machines/mach_wsl/dirs", map[string]any{"remove": []string{"~/old"}}); code != 409 || m["error"] != "too_old" {
		t.Fatalf("too old: %d %v", code, m)
	}
}

func TestMachineDirsOverNodeAndCompatibility(t *testing.T) {
	r := newRig(t)
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: &console.Local{Home: t.TempDir()}}
	r.app.Config.Handler = b.Handler()
	target, _ := url.Parse(r.hubURL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	status := 200
	message := ""
	errorCode := "permission_denied"
	calls := 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/v1/machines/far/dirs" {
			proxy.ServeHTTP(w, q)
			return
		}
		calls++
		var req map[string]any
		if err := json.NewDecoder(q.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req) != 1 || req["add"] == nil {
			t.Errorf("unexpected node request: %v", req)
		}
		if status != 200 {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": errorCode, "message": message})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"cli": "dirs", "dirs": map[string]any{"dirs": []string{"~/code", "~/extra"}, "changed": true}})
	}))
	t.Cleanup(hs.Close)
	code, h, _ := r.do("POST", "/app/hubs", map[string]string{"name": "proxy", "url": hs.URL, "token": r.consoleToken("dirs")})
	if code != 201 {
		t.Fatalf("hub: %d %v", code, h)
	}
	path := "/app/hubs/" + h["id"].(string) + "/machines/far/dirs"
	code, got, _ := r.do("POST", path, map[string]any{"add": []string{"~/extra"}})
	if code != 200 || got["via"] != "node" || calls != 1 {
		t.Fatalf("node: %d %v calls=%d", code, got, calls)
	}
	for _, tc := range []struct {
		status, wantStatus       int
		errorCode, message, code string
	}{
		{403, 403, "permission_denied", "only the owner of this computer may allow folders", "permission_denied"},
		{403, 409, "permission_denied", `cannot spawn "dirs" (allowed: claude, codex)`, "too_old"},
		// An old Hub's catch-all sends JSON, rather than a plain 404.
		{404, 409, "not_found", "no route for POST /v1/machines/far/dirs", "hub_too_old"},
		{404, 404, "not_found", "machine far not found", "not_found"},
	} {
		status, errorCode, message = tc.status, tc.errorCode, tc.message
		code, got, _ = r.do("POST", path, map[string]any{"add": []string{"~/extra"}})
		if code != tc.wantStatus || got["error"] != tc.code || strings.Contains(fmt.Sprint(got["suggestion"]), "machine dirs") {
			t.Fatalf("compat %d: %d %v", status, code, got)
		}
	}
	before := calls
	code, got, _ = r.do("POST", path, map[string]any{"add": []string{"~/extra"}, "remove": []string{"~"}})
	if code != 409 || got["error"] != "add_only" || calls != before {
		t.Fatalf("remove: %d %v", code, got)
	}
}
