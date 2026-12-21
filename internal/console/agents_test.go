package console_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/harness/machinenode"
)

// fakeAgents makes a home with the given agent CLIs installed in ~/bin and a
// Local that finds them there and runs them through run.
func fakeAgents(t *testing.T, installed []string, run func(name string, args ...string) ([]byte, error)) (*console.Local, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLIs are shell-style executables")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0o755)
	for _, n := range installed {
		os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\n"), 0o755)
	}
	return &console.Local{Home: home, Dirs: []string{bin}, BundledAgentPaths: func(string) []string { return nil },
		LookPath: func(string) (string, error) { return "", errors.New("not on PATH") },
		Run: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			return run(filepath.Base(name), args...)
		}}, home
}

func byCLI(as []console.LocalAgent) map[string]console.LocalAgent {
	m := map[string]console.LocalAgent{}
	for _, a := range as {
		m[a.CLI] = a
	}
	return m
}

// The machine's session picker must not offer CLIs that its inventory omits.
func TestLocalAgentCatalogCoversSpawnableCLIs(t *testing.T) {
	l, _ := fakeAgents(t, nil, func(string, ...string) ([]byte, error) { return nil, errors.New("not installed") })
	got := byCLI(l.LocalAgents(context.Background()))
	for _, cli := range machinenode.SpawnableCLIs {
		a, ok := got[cli]
		if !ok || a.Install == "" || a.Login == "" || a.State != "missing" {
			t.Errorf("%s has no usable inventory entry: %+v", cli, a)
		}
	}
}

func TestOfficialCLIPathsAndAliases(t *testing.T) {
	for _, tc := range []struct{ cli, dir, binary string }{
		{"opencode", ".opencode/bin", "opencode"},
		{"cursor", ".cursor/bin", "agent"},
		{"qoder", ".local/bin", "qoder"},
		{"kiro", ".local/bin", "kiro-cli"},
		{"pi", ".local/bin", "pi"},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			l, home := fakeAgents(t, nil, func(_ string, args ...string) ([]byte, error) {
				if len(args) == 1 && args[0] == "--version" {
					return []byte("1.2.3"), nil
				}
				return nil, errors.New("unexpected probe")
			})
			bin := filepath.Join(home, filepath.FromSlash(tc.dir), tc.binary)
			l.Dirs = append(l.Dirs, filepath.Join(home, ".local", "bin"))
			if err := os.MkdirAll(filepath.Dir(bin), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bin, []byte("fixture executable"), 0755); err != nil {
				t.Fatal(err)
			}
			a := byCLI(l.LocalAgents(context.Background()))[tc.cli]
			if a.State == "missing" || a.Path != bin || a.Version != "1.2.3" {
				t.Fatalf("native install not detected: %+v", a)
			}
		})
	}
}

func TestLocalAgentsRejectGrokAsCursor(t *testing.T) {
	for _, version := range []string{
		"grok 2.0.25 (d45bc0d81417, public 1.0.112) [unified]",
		"Grok 2.0.21 (87734434fd21, public 1.0.112) [unified]",
		"Cursor Agent 1.2.3",
		"2026.12.01-abcdef",
	} {
		t.Run(version, func(t *testing.T) {
			l, home := fakeAgents(t, []string{"cursor-agent", "grok"}, func(name string, args ...string) ([]byte, error) {
				if len(args) != 1 || args[0] != "--version" {
					t.Errorf("unexpected probe: %s %v", name, args)
					return nil, errors.New("unexpected probe")
				}
				if name == "grok" {
					return []byte("grok 2.0.25 (d45bc0d81417, public 1.0.112) [unified]"), nil
				}
				return []byte(version), nil
			})
			// Grok also creates this directory; it must not establish identity.
			if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
				t.Fatal(err)
			}
			for range 2 { // Check the cached version path as well.
				got := byCLI(l.LocalAgents(t.Context()))
				cursor := got["cursor"]
				if strings.HasPrefix(strings.ToLower(version), "grok ") {
					if cursor.State != "missing" || cursor.Path != "" || cursor.Version != "" || cursor.Login != "cursor-agent login" {
						t.Fatalf("Grok alias offered as Cursor: %+v", cursor)
					}
				} else if cursor.State == "missing" || cursor.Version != version || cursor.Path == "" {
					t.Fatalf("Cursor no longer detected: %+v", cursor)
				}
				if grok := got["grok"]; grok.State == "missing" || !strings.HasPrefix(grok.Version, "grok 2.0.25") || grok.Path == "" {
					t.Fatalf("Grok detection changed: %+v", grok)
				}
			}
		})
	}
}

func TestLocalAgents(t *testing.T) {
	codexSignedIn := false
	l, home := fakeAgents(t, []string{"claude", "codex", "opencode"}, func(name string, args ...string) ([]byte, error) {
		switch {
		case len(args) == 1 && args[0] == "--version":
			return []byte(name + " 1.2.3\n"), nil
		case name == "codex" && len(args) == 2 && args[0] == "login":
			if codexSignedIn {
				return []byte("Logged in using ChatGPT\n"), nil
			}
			return []byte("Not logged in\n"), errors.New("exit status 1")
		case name == "security":
			return nil, errors.New("exit status 44") // no keychain item
		}
		t.Errorf("unexpected run: %s %v", name, args)
		return nil, errors.New("unexpected")
	})

	got := byCLI(l.LocalAgents(context.Background()))
	if c := got["claude"]; c.State != "signed_out" || c.Version != "claude 1.2.3" || c.Path == "" || c.Login != "claude" {
		t.Fatalf("claude: %+v", c)
	}
	if c := got["codex"]; c.State != "signed_out" || c.Install != npmCmd("@openai/codex") || c.Needs != "npm" ||
		c.InstallMirror != npmCmd("@openai/codex")+" --registry=https://registry.npmmirror.com" {
		t.Fatalf("codex: %+v", c)
	}
	if g := got["gemini"]; g.State != "missing" || g.Path != "" {
		t.Fatalf("gemini: %+v", g)
	}
	if o := got["opencode"]; o.State != "unknown" { // installed, sign-in not visible: never "signed_out"
		t.Fatalf("opencode: %+v", o)
	}

	// Signed in: Claude Code's account in .claude.json, codex by its status command.
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"x"}}`), 0o600)
	codexSignedIn = true
	got = byCLI(l.LocalAgents(context.Background()))
	if got["claude"].State != "ready" || got["codex"].State != "ready" {
		t.Fatalf("signed in: %+v %+v", got["claude"], got["codex"])
	}

	// A provider in Claude Code's settings works without a sign-in; so does
	// a provider in codex's config.
	os.Remove(filepath.Join(home, ".claude.json"))
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"k"}}`), 0o600)
	codexSignedIn = false
	os.MkdirAll(filepath.Join(home, ".codex"), 0o700)
	os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("model_provider = \"x\"\n"), 0o600)
	got = byCLI(l.LocalAgents(context.Background()))
	if got["claude"].State != "ready" || got["codex"].State != "unknown" {
		t.Fatalf("providers: %+v %+v", got["claude"], got["codex"])
	}
}

func TestAgentTerminal(t *testing.T) {
	l, _ := fakeAgents(t, nil, func(string, ...string) ([]byte, error) { return nil, errors.New("not installed") })
	var opened []string
	l.OpenTerminal = func(command string, env []string) error {
		opened = append(opened, command)
		if command == "codex login" {
			return errors.New("no terminal")
		}
		return nil
	}
	app := httptest.NewServer((&console.Backend{Local: l}).Handler())
	defer app.Close()
	post := func(path string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		resp, err := http.Post(app.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	if code, m := post("/app/local/agents/codex/terminal", map[string]string{"action": "install_mirror"}); code != 200 || m["opened"] != true ||
		m["command"] != npmCmd("@openai/codex")+" --registry=https://registry.npmmirror.com" {
		t.Fatalf("install: %d %v", code, m)
	}
	// No terminal could be opened: the app gets the command to show.
	if code, m := post("/app/local/agents/codex/terminal", map[string]string{"action": "login"}); code != 200 || m["opened"] != false || m["command"] != "codex login" {
		t.Fatalf("login: %d %v", code, m)
	}
	if code, _ := post("/app/local/agents/codex/terminal", map[string]string{"action": "rm -rf /"}); code != 400 {
		t.Fatalf("unknown action: %d", code)
	}
	if code, _ := post("/app/local/agents/nope/terminal", map[string]string{"action": "install"}); code != 404 {
		t.Fatalf("unknown cli: %d", code)
	}
	if len(opened) != 2 {
		t.Fatalf("opened: %v", opened)
	}
	resp, err := http.Get(app.URL + "/app/local/agents")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list struct{ Agents []console.LocalAgent }
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list.Agents) < 4 || list.Agents[0].CLI != "claude" || list.Agents[0].State != "missing" {
		t.Fatalf("list: %+v", list.Agents)
	}
}

// npmCmd is how the App installs an npm package: into ~/.local off Windows
// (npm's global folder may belong to another user of the computer).
func npmCmd(pkg string) string {
	if runtime.GOOS == "windows" {
		return "npm install -g " + pkg
	}
	return `npm install -g --prefix "$HOME/.local" ` + pkg
}

func TestLocalAgentOpaqueAuthUsesRecentSuccess(t *testing.T) {
	t.Setenv("QODER_CONFIG_DIR", "")
	t.Setenv("QODER_PERSONAL_ACCESS_TOKEN", "")
	l, home := fakeAgents(t, []string{"qodercli"}, func(_ string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--version" {
			return []byte("1.0.0"), nil
		}
		t.Fatal("readiness must not invoke a model or sign-in command")
		return nil, errors.New("unexpected command")
	})
	dir := filepath.Join(home, ".myco")
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "demo.yaml"), []byte("agent: demo\nrunner:\n  harness: auto\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := byCLI(l.LocalAgents(context.Background()))["qoder"].State; got != "unknown" {
		t.Fatalf("no proof: %s", got)
	}
	b, _ := json.Marshal(map[string]any{"success": map[string]any{"cli": "qoder", "at": time.Now().Add(-time.Minute)}})
	if err := os.WriteFile(filepath.Join(dir, "state", "demo.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if got := byCLI(l.LocalAgents(context.Background()))["qoder"].State; got != "ready" {
		t.Fatalf("success proof: %s", got)
	}
	if err := os.Remove(filepath.Join(home, "bin", "qodercli")); err != nil {
		t.Fatal(err)
	}
	if got := byCLI(l.LocalAgents(context.Background()))["qoder"].State; got != "missing" {
		t.Fatalf("success cannot resurrect a missing CLI: %s", got)
	}
}

func TestWorkBuddyBundleFallback(t *testing.T) {
	l, home := fakeAgents(t, nil, func(name string, args ...string) ([]byte, error) { return []byte("2.106.4"), nil })
	bundled := filepath.Join(home, "WorkBuddy bundle", "codebuddy")
	if err := os.MkdirAll(filepath.Dir(bundled), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("#!/usr/bin/env node\n"), 0755); err != nil {
		t.Fatal(err)
	}
	l.BundledAgentPaths = func(binary string) []string {
		if binary != "codebuddy" {
			t.Fatalf("unexpected bundle lookup %s", binary)
		}
		return []string{bundled}
	}
	got := byCLI(l.LocalAgents(context.Background()))["codebuddy"]
	if got.Path != bundled || got.State == "missing" || got.Version != "2.106.4" {
		t.Fatalf("bundle not discovered: %+v", got)
	}
	// Explicit PATH entries still take priority over the desktop bundle.
	l.LookPath = func(binary string) (string, error) {
		if binary == "codebuddy" {
			return filepath.Join(home, "path-cli"), nil
		}
		return "", errors.New("missing")
	}
	if got := byCLI(l.LocalAgents(context.Background()))["codebuddy"]; got.Path == bundled {
		t.Fatal("bundle shadowed PATH")
	}
}

// Installing the official CLI must be sufficient; a community wrapper is not
// evidence that the official program is installed or signed in.
func TestAntigravityOfficialCLI(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	for _, installed := range []string{"agy", "google-antigravity-acp", "windows-native"} {
		t.Run(installed, func(t *testing.T) {
			if installed == "windows-native" && runtime.GOOS != "windows" {
				t.Skip("Windows installer location")
			}
			home := t.TempDir()
			bin := filepath.Join(home, ".local", "bin")
			name := installed
			if installed == "windows-native" {
				bin = filepath.Join(home, "AppData", "Local", "agy", "bin")
				name = "agy"
			}
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			if err := os.MkdirAll(bin, 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(bin, name)
			if err := os.WriteFile(path, []byte("fixture executable"), 0755); err != nil {
				t.Fatal(err)
			}
			l := &console.Local{Home: home, Dirs: []string{filepath.Join(home, ".local", "bin")}, BundledAgentPaths: func(string) []string { return nil },
				LookPath: func(string) (string, error) { return "", errors.New("not on PATH") },
				Run: func(_ context.Context, _ []string, got string, args ...string) ([]byte, error) {
					if got == path && len(args) == 1 && args[0] == "--version" {
						return []byte("1.5.20\n"), nil
					}
					return nil, errors.New("unexpected probe")
				}}
			a := byCLI(l.LocalAgents(context.Background()))["antigravity"]
			if installed != "google-antigravity-acp" {
				if a.State != "unknown" || a.Path != path || a.Version != "1.5.20" {
					t.Fatalf("official CLI: %+v", a)
				}
			} else if a.State != "missing" {
				t.Fatalf("wrapper alone must not count: %+v", a)
			}
			script := "https://antigravity.google/cli/install.sh"
			if runtime.GOOS == "windows" {
				script = "https://antigravity.google/cli/install.ps1"
			}
			if a.Needs != "" || a.InstallMirror != "" || a.Login != "agy" || !strings.Contains(a.Install, script) {
				t.Fatalf("official commands: %+v", a)
			}
		})
	}
}
