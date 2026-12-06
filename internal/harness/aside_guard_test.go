//go:build darwin || linux

package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAsideGuardSetupFailureIsRequestLocal(t *testing.T) {
	if runtime.GOOS == "linux" {
		if _, e := exec.LookPath("bwrap"); e != nil {
			if os.Getenv("ASIDE_GUARD_REQUIRED") == "1" {
				t.Fatal(e)
			}
			t.Skip("bubblewrap not installed")
		}
	}
	p := filepath.Join(t.TempDir(), "not-a-directory")
	if e := os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := AsideGuard(context.Background(), p, nil); e == nil || errors.Is(e, ErrAsideUnsupported) {
		t.Fatal("temporary file error disabled installed sandbox", e)
	}
}

func TestAsideGuardNamespaceRejectionIsPermanent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("bubblewrap namespace failure")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "bwrap")
	if e := os.WriteFile(binary, []byte("#!/bin/sh\nexit 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	if _, e := AsideGuard(context.Background(), dir, nil); !errors.Is(e, ErrAsideUnsupported) {
		t.Fatal("blocked namespace remained retryable", e)
	}
}
