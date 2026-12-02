package runcontext

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPinnedCLIProtocolGateAndDowngradeIsolation(t *testing.T) {
	dir := t.TempDir()
	name := "myco"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(dir, name)
	source := filepath.Join(dir, "main.go")
	err := os.WriteFile(source, []byte("package main\nimport(\"os\";\"fmt\";\"time\")\nfunc main(){if p:=os.Getenv(\"MYCO_CAPS_WAIT_FILE\");p!=\"\" {os.WriteFile(p,[]byte(\"ready\"),0600);for{time.Sleep(time.Second)}};if os.Getenv(\"MYCO_CONTEXT_CAPS_FIXTURE\")==\"legacy-context\" {fmt.Println(`{\"run_context_protocol\":1}`);return};if os.Getenv(\"MYCO_CONTEXT_CAPS_FIXTURE\")==\"new\" {fmt.Println(`{\"run_context_protocol\":2}`)}else{os.Exit(2)}}\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-p", "1", "-o", bin, source)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GO111MODULE=off", "GOWORK=off", "GOFLAGS=", "GOMAXPROCS=2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build native CLI fixture: %v %s", err, out)
	}
	for _, mode := range []string{"new", "legacy-context", "old"} {
		t.Run(mode, func(t *testing.T) {
			s, err := New(filepath.Join(t.TempDir(), "runner.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			env := append(os.Environ(), "MYCO_BIN="+bin, "MYCO_CONTEXT_CAPS_FIXTURE="+mode, "MYCO_CAPS_WAIT_FILE=", "GORACE=atexit_sleep_ms=0")
			pinned, ok := s.CLI(t.Context(), env)
			if (mode == "new") != ok {
				t.Fatal("incorrect compatibility gate")
			}
			if ok {
				if pinned == bin {
					t.Fatal("CLI was not pinned independently of PATH replacement")
				}
				if _, err := os.Stat(pinned); err != nil {
					t.Fatal(err)
				}
				if again, ok := s.CLI(t.Context(), env); !ok || again != pinned {
					t.Fatal("stable executable was not reused")
				}
			}
		})
	}
	t.Run("cancelled-probe-is-retryable", func(t *testing.T) {
		store, err := New(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		ready := filepath.Join(t.TempDir(), "ready")
		env := append(os.Environ(), "MYCO_BIN="+bin, "MYCO_CONTEXT_CAPS_FIXTURE=new", "MYCO_CAPS_WAIT_FILE="+ready)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan bool, 1)
		go func() { _, ok := store.CLI(ctx, env); done <- ok }()
		deadline := time.After(7 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			select {
			case <-deadline:
				t.Fatal("probe did not start")
			case <-time.After(5 * time.Millisecond):
			}
		}
		cancel()
		if <-done {
			t.Fatal("cancelled probe succeeded")
		}
		env = append(env, "MYCO_CAPS_WAIT_FILE=")
		if _, ok := store.CLI(t.Context(), env); !ok {
			t.Fatal("cancelled probe poisoned the next turn")
		}
	})

}
