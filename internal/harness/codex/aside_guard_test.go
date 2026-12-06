//go:build darwin || linux

package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

func TestAsideGuardDeniesCredentialReads(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	secret := filepath.Join(dir, "credentials")
	if e := os.Mkdir(secret, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(secret, "token")
	_ = os.WriteFile(path, []byte("synthetic-not-a-real-secret"), 0600)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wrapper, e := asideGuard(ctx, dir, []string{secret})
	if e != nil {
		if os.Getenv("ASIDE_GUARD_REQUIRED") == "1" {
			t.Fatal("required OS guard unavailable", e)
		}
		t.Skip("OS guard unavailable")
	}
	run := func(binary string, args ...string) (harness.ProcessResult, error) {
		all := append(append([]string(nil), wrapper[1:]...), binary)
		all = append(all, args...)
		return harness.Exec(ctx, harness.Process{Binary: wrapper[0], Args: all, Workdir: dir})
	}
	if _, e = run("/usr/bin/true"); e != nil {
		if os.Getenv("ASIDE_GUARD_REQUIRED") == "1" {
			t.Fatal("required OS guard unavailable", e)
		}
		t.Skip("host does not permit a nested OS guard")
	}
	out, e := run("/bin/cat", path)
	if e == nil || strings.Contains(out.Stdout, "synthetic-not-a-real-secret") {
		t.Fatal("private credential path was readable")
	}
	ordinary := filepath.Join(dir, "project.txt")
	_ = os.WriteFile(ordinary, []byte("project"), 0600)
	out, e = run("/bin/cat", ordinary)
	if e != nil || out.Stdout != "project" {
		t.Fatal("ordinary project read was blocked")
	}
}
