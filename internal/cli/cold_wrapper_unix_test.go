//go:build darwin || linux

package cli

import (
	"bufio"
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

	"github.com/myco-ai/myco/internal/runcontext"
)

// Persistent wrappers and tool servers inherit an immutable task environment.
// Runner tests verify that Prepare receives this environment before launch.
func TestColdTaskEnvironmentSupportsPersistentWrapper(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"message":{"id":"msg_reply","status":"done"},"agents":[]}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	env := []string{"PATH=" + os.Getenv("PATH")}
	exe, _ := os.Executable()
	env = append(env, runcontext.Legacy(runcontext.Data{Message: "msg_first", Type: "task"})...)
	env = append(env, "MYCO_TEST_CONTEXT_INVOKE=1", "MYCO_TEST_CONTEXT_EXE="+exe, "MYCO_HUB="+srv.URL, "MYCO_TOKEN=fixture-token", "MYCO_AGENT=fixture", "MYCO_CONFIG="+filepath.Join(dir, "profile.yaml"), "HOME="+dir)
	// W: the long-lived agent. For each line it reads, it forks a fresh tool shell.
	w := exec.Command("/bin/sh", "-c", `printf 'ready\n'; while read cmd; do sh -c "$cmd" 2>&1; printf 'rc=%s\n' $?; done`)
	w.Env = env
	stdin, _ := w.StdinPipe()
	stdout, _ := w.StdoutPipe()
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Process.Kill(); _ = w.Wait() }()
	rd := bufio.NewReader(stdout)
	rd.ReadString('\n')
	run := func(cmd string) string {
		io.WriteString(stdin, cmd+"\n")
		var out strings.Builder
		for {
			l, err := rd.ReadString('\n')
			out.WriteString(l)
			if err != nil || strings.HasPrefix(l, "rc=") {
				return out.String()
			}
		}
	}
	check := func(cmd string) {
		t.Helper()
		out := run(cmd)
		if !strings.Contains(out, "rc=0") || strings.Contains(out, "run_context_origin") {
			t.Fatal(out)
		}
	}
	check(`"$MYCO_TEST_CONTEXT_EXE" myco-context-fixture message reply --body ok`)
	// Another turn can publish anything; it cannot mutate W's inherited task.
	store, err := runcontext.New(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.Publish(t.Context(), "session", runcontext.Data{Message: "msg_second", Type: "task"}); err != nil {
		t.Fatal(err)
	}
	check(`"$MYCO_TEST_CONTEXT_EXE" myco-context-fixture message reply --body "tests pass from A"`)
	check(`"$MYCO_TEST_CONTEXT_EXE" myco-context-fixture agent list`)
	mu.Lock()
	defer mu.Unlock()
	replies := 0
	for _, p := range paths {
		if strings.Contains(p, "msg_second") {
			t.Fatal("background wrapper adopted later task", paths)
		}
		if strings.HasSuffix(p, "/msg_first/reply") {
			replies++
		}
	}
	if replies != 2 {
		t.Fatal("missing original-task replies", paths)
	}
}
