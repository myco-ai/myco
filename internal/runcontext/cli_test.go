package runcontext

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPinnedCLIProtocolGateAndDowngradeIsolation(t *testing.T) {
	dir := t.TempDir()
	name := "myco"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(dir, name)
	source := filepath.Join(dir, "main.go")
	err := os.WriteFile(source, []byte("package main\nimport(\"os\";\"fmt\")\nfunc main(){if os.Getenv(\"MYCO_CONTEXT_CAPS_FIXTURE\")==\"new\" {fmt.Println(`{\"run_context_protocol\":1}`)}else{os.Exit(2)}}\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-p", "1", "-o", bin, source)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GO111MODULE=off", "GOWORK=off", "GOFLAGS=", "GOMAXPROCS=2")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build native CLI fixture: %v %s", err, out)
	}
	for _, mode := range []string{"new", "old"} {
		t.Run(mode, func(t *testing.T) {
			s, err := New(filepath.Join(t.TempDir(), "runner.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			env := append(os.Environ(), "MYCO_BIN="+bin, "MYCO_CONTEXT_CAPS_FIXTURE="+mode, "GORACE=atexit_sleep_ms=0")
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
}
