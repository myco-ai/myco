package harness

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAgentBinaryOverrideAndPathPrecedence(t *testing.T) {
	for _, binary := range []string{"custom-codebuddy", "/custom/codebuddy", "claude"} {
		if got := ResolveAgentBinary(binary); got != binary {
			t.Fatalf("override %q became %q", binary, got)
		}
	}
	dir := t.TempDir()
	name := "codebuddy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("test"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if runtime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE;.CMD")
	}
	if got := ResolveAgentBinary("codebuddy"); got != p {
		t.Fatalf("PATH must win: %q", got)
	}
}

func TestAgentOfficialBinaryAliases(t *testing.T) {
	for _, tc := range []struct{ binary, alias string }{{"qodercli", "qoder"}, {"cursor-agent", "agent"}} {
		t.Run(tc.binary, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("PATHEXT", ".EXE;.CMD")
			write := func(name string) string {
				if runtime.GOOS == "windows" {
					name += ".exe"
				}
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte("test"), 0755); err != nil {
					t.Fatal(err)
				}
				return p
			}
			alias := write(tc.alias)
			if got := ResolveAgentBinary(tc.binary); got != alias {
				t.Fatalf("alias = %q, want %q", got, alias)
			}
			canonical := write(tc.binary)
			if got := ResolveAgentBinary(tc.binary); got != canonical {
				t.Fatalf("canonical must win: %q", got)
			}
			if got := ResolveAgentBinary(filepath.Join(dir, "custom")); got != filepath.Join(dir, "custom") {
				t.Fatalf("explicit override changed: %q", got)
			}
		})
	}
}

func TestNativeCLIWithoutShellPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PATHEXT", ".EXE;.CMD")
	for _, tc := range []struct{ binary, dir, name string }{
		{"opencode", ".opencode/bin", "opencode"},
		{"cursor-agent", ".local/bin", "agent"},
		{"qodercli", ".local/bin", "qoder"},
		{"kiro-cli", ".local/bin", "kiro-cli"},
		{"agy", "AppData/Local/agy/bin", "agy"},
	} {
		name := tc.name
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		p := filepath.Join(home, filepath.FromSlash(tc.dir), name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("test"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := ResolveAgentBinary(tc.binary); got != p {
			t.Fatalf("%s without shell PATH = %q, want %q", tc.binary, got, p)
		}
	}
}
