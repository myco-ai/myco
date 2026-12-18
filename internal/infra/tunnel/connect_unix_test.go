//go:build !windows

package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connecthost"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectRunUsesPrivateTokenFileAndCleansIt(t *testing.T) {
	dir := t.TempDir()
	var hostID string
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			json.NewEncoder(w).Encode(api.ConnectToken{Token: "fixture-run-token"})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/heartbeat") {
			select {
			case started <- struct{}{}:
			default:
			}
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
			return
		}
		json.NewEncoder(w).Encode(api.ConnectHost{ID: hostID, State: "ready", URL: "https://c-demo.example.com", Port: 7777})
	}))
	defer server.Close()
	s, err := connecthost.NewState(server.URL, "demo", 7777)
	if err != nil {
		t.Fatal(err)
	}
	s.Owner = "demo"
	hostID = s.ID
	s.Enabled = true
	if err = s.Save(dir); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "cloudflared")
	code := `#!/bin/sh
if [ "$1 $2 $3" = "tunnel run --help" ]; then echo --token-file; exit 0; fi
[ "$1 $2" = 'tunnel --metrics' ] || exit 12
[ "$4 $5 $6" = '--no-autoupdate run --token-file' ] || exit 12
case "$3" in 127.0.0.1:*) ;; *) exit 15;; esac
[ -z "$MYCO_CONNECT_CF_TOKEN$TUNNEL_TOKEN" ] || exit 13
[ "$(cat "$7")" = 'fixture-run-token' ] || exit 14
printf '%s' "$7" > "${7}.observed"
exec sleep 30
`
	if err = os.WriteFile(script, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYCO_CONNECT_CF_TOKEN", "fixture-account-do-not-inherit")
	t.Setenv("TUNNEL_TOKEN", "fixture-other-tunnel-do-not-inherit")
	c := &Connect{o: Options{StateDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, state: s, bin: script}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err = c.Prepare(context.Background(), "http://127.0.0.1:7777"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Prepare(context.Background(), "http://192.0.2.1:7777"); err == nil {
		t.Fatal("accepted remote origin")
	}
	if _, err = c.Prepare(context.Background(), "http://127.0.0.1:8888"); err == nil {
		t.Fatal("accepted another port")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx, "http://127.0.0.1:7777", nil) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("child did not start")
	}
	// Heartbeat follows Start; wait for the shell's actual validation, not scheduling.
	var observed string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		files, _ := filepath.Glob(filepath.Join(dir, "*.observed"))
		if len(files) > 0 {
			b, _ := os.ReadFile(files[0])
			observed = string(b)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if observed == "" {
		t.Fatal("child arguments, environment or file validation failed")
	}
	st, err := os.Stat(observed)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child did not stop")
	}
	if _, err = os.Stat(observed); !os.IsNotExist(err) {
		t.Fatal("run token file survived", err)
	}
	if err = os.WriteFile(script, []byte("#!/bin/sh\necho unsupported\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Prepare(context.Background(), "http://127.0.0.1:7777"); err == nil {
		t.Fatal("old cloudflared accepted")
	}

}

func TestConnectMonitorTracksReadyWithoutAccountRequests(t *testing.T) {
	var healthy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(503)
			fmt.Fprint(w, `{"readyConnections":0}`)
			return
		}
		fmt.Fprint(w, `{"readyConnections":4}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	c := &Connect{o: Options{StateDir: dir}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	updates := make(chan string)
	go func() { defer close(done); c.monitorReadiness(ctx, updates) }()
	defer func() { cancel(); <-done }()
	updates <- strings.TrimPrefix(server.URL, "http://")
	wait := func(state string, count int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			v := connecthost.ReadReadiness(dir, time.Now())
			if v.State == state && v.ReadyConnections == count {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("missing %s with %d connections", state, count)
	}
	wait("connecting", 0)
	healthy.Store(true)
	wait("connected", 4)
	healthy.Store(false)
	wait("connecting", 0)
	healthy.Store(true)
	wait("connected", 4)
}
