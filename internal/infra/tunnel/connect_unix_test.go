//go:build !windows

package tunnel

import (
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connecthost"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConnectRunUsesPrivateTokenFileAndCleansIt(t *testing.T) {
	dir := t.TempDir()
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
		json.NewEncoder(w).Encode(api.ConnectHost{ID: "demo", State: "ready", URL: "https://c-demo.example.com", Port: 7777})
	}))
	defer server.Close()
	s, err := connecthost.NewState(server.URL, "demo", 7777)
	if err != nil {
		t.Fatal(err)
	}
	s.Owner = "demo"
	script := filepath.Join(dir, "cloudflared")
	code := `#!/bin/sh
[ "$1 $2 $3 $4" = 'tunnel --no-autoupdate run --token-file' ] || exit 12
[ -z "$MYCO_CONNECT_CF_TOKEN" ] || exit 13
[ "$(cat "$5")" = 'fixture-run-token' ] || exit 14
printf '%s' "$5" > "${5}.observed"
exec sleep 30
`
	if err = os.WriteFile(script, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYCO_CONNECT_CF_TOKEN", "fixture-account-do-not-inherit")
	c := &Connect{o: Options{StateDir: dir, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, state: s, bin: script}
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
}
