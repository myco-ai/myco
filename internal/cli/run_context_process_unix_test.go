//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/runcontext"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "myco-context-fixture" && os.Getenv("MYCO_TEST_CONTEXT_INVOKE") == "1" {
		os.Exit(Run(context.Background(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr, os.Getenv, false))
	}
	os.Exit(m.Run())
}

func TestBackgroundChildCannotAdoptNextTurnDefaults(t *testing.T) {
	t.Setenv("CLAUDE_CODE_REMOTE_SESSION_ID", "fixture-remote-session")
	for _, mode := range []string{"child", "exec", "placeholder", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"message":{"id":"msg_reply","status":"done"}}`)
			}))
			defer srv.Close()
			dir := t.TempDir()
			store, err := runcontext.New(filepath.Join(dir, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			a, err := store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_first", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			if err := runcontext.BindProcess(os.Getpid(), a.Environment()); err != nil {
				t.Fatal(err)
			}
			env := []string{}
			for _, kv := range os.Environ() {
				if !strings.HasPrefix(kv, "MYCO_") && !strings.HasPrefix(kv, "CLAUDE") {
					env = append(env, kv)
				}
			}
			exe, _ := os.Executable()
			env = append(env, a.Environment()...)
			env = append(env, "MYCO_TEST_CONTEXT_INVOKE=1", "MYCO_TEST_CONTEXT_EXE="+exe, "MYCO_HUB="+srv.URL, "MYCO_TOKEN=fixture-token", "MYCO_AGENT=fixture", "MYCO_CONFIG="+filepath.Join(dir, "profile.yaml"), "HOME="+dir)
			// This shell is the background job launched in A. Do not let it invoke
			// the real CLI implementation until B has been atomically published.
			invocation := `"$MYCO_TEST_CONTEXT_EXE" myco-context-fixture message reply --body "tests pass from A"`
			if mode == "exec" {
				invocation = "exec " + invocation
			}
			if mode == "explicit" {
				invocation += " --id msg_first"
			}
			if mode == "placeholder" {
				invocation += ` --id "$MYCO_MESSAGE_ID"`
			}
			cmd := exec.Command("/bin/sh", "-c", "printf 'ready\\n'; read go; "+invocation)
			cmd.Env = env
			stdin, _ := cmd.StdinPipe()
			stdout, _ := cmd.StdoutPipe()
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			reader := bufio.NewReader(stdout)
			if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatal("background child not ready", line, err)
			}
			if err := a.End(); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_second", Type: "task"}); err != nil {
				t.Fatal(err)
			}
			// Allow a fresh process to have an unambiguous birth time on coarse clocks.
			time.Sleep(30 * time.Millisecond)
			_, _ = io.WriteString(stdin, "go\n")
			_ = stdin.Close()
			_, _ = io.ReadAll(reader)
			err = cmd.Wait()
			mu.Lock()
			got := append([]string{}, paths...)
			mu.Unlock()
			if mode == "explicit" {
				if err != nil || len(got) == 0 || !strings.HasSuffix(got[len(got)-1], "/msg_first/reply") {
					t.Fatal("explicit original task failed", err, got, stderr.String())
				}
				for _, path := range got {
					if strings.Contains(path, "msg_second") {
						t.Fatal("explicit original task adopted B", got)
					}
				}
			} else if err == nil || len(got) != 0 || !strings.Contains(stderr.String(), "run_context_origin") || !strings.Contains(stderr.String(), "explicit") {
				t.Fatal("old child adopted B", err, got, stderr.String())
			}
			// A genuinely fresh foreground invocation still receives B's defaults.
			fresh := exec.Command(exe, "myco-context-fixture", "message", "reply", "--body", "-h")
			fresh.Env = env
			if out, err := fresh.CombinedOutput(); err != nil {
				t.Fatalf("fresh current-turn CLI failed: %v %s", err, out)
			}
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(paths[len(paths)-1], "msg_second") {
				t.Fatal("fresh CLI not bound to B", paths)
			}
		})
	}
}
