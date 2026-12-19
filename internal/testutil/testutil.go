// Package testutil has test helpers for the differences between Unix and
// Windows.
package testutil

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/myco-ai/myco/internal/infra/diskspace"
)

// SetHome points the home directory at dir for the test: HOME on Unix, and
// USERPROFILE too on Windows, where os.UserHomeDir ignores HOME.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", dir)
	}
}

// NeedsPOSIXShell skips tests whose fixtures are sh scripts or sh commands
// (fake agent CLIs, `sleep`, `>&2`).
func NeedsPOSIXShell(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts as fixtures")
	}
}

// NeedsUnixPermissions skips assertions on file mode bits, which Windows
// does not have (access is by ACL; Go reports 0666/0444).
func NeedsUnixPermissions(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("file mode bits do not exist on Windows")
	}
}

// TempDir returns a physical temporary path. macOS's default TMPDIR starts
// with /var, a symlink to /private/var: secure file stores reject symlink
// ancestors, and child processes report the physical working directory.
// Resolve the fixture root instead of weakening either production check.
func TempDir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// AmpleDiskSpace is a deterministic volume probe for ordinary API fixtures.
// It preserves the real reserve policy; admission/low-space tests supply
// their own boundary samples or exercise diskspace.Check directly.
func AmpleDiskSpace(string) (diskspace.Space, error) {
	return diskspace.Space{Available: 1 << 40, Total: 2 << 40}, nil
}
