package sessionimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckLocalIdentityFolderAndConfiguredHome(t *testing.T) {
	for _, h := range []string{"claude", "codex"} {
		t.Run(h, func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			c := Conversation{Harness: h, SessionID: "native-id", Workdir: cwd, Forkable: true}
			p := filepath.Join(home, ".claude", "projects", "-project", "native-id.jsonl")
			var row any = map[string]any{"sessionId": c.SessionID, "cwd": cwd}
			key := "CLAUDE_CONFIG_DIR"
			if h == "codex" {
				key = "CODEX_HOME"
				p = filepath.Join(home, ".codex", "sessions", "2026", "11", "01", "rollout-native-id.jsonl")
				row = map[string]any{"type": "session_meta", "payload": map[string]any{"id": c.SessionID, "cwd": cwd}}
			}
			os.MkdirAll(filepath.Dir(p), 0700)
			b, _ := json.Marshal(row)
			os.WriteFile(p, append(b, '\n'), 0600)
			empty := func(string) string { return "" }
			CheckLocal(&c, home, empty)
			if c.Unsupported != "" {
				t.Fatal(c.Unsupported)
			}
			mismatch := c
			mismatch.Workdir = t.TempDir()
			CheckLocal(&mismatch, home, empty)
			if mismatch.Unsupported == "" {
				t.Fatal("accepted mismatched cwd")
			}
			configured := c
			CheckLocal(&configured, home, func(k string) string {
				if k == key {
					return t.TempDir()
				}
				return ""
			})
			if configured.Unsupported == "" {
				t.Fatal("fell back to another CLI account home")
			}
			wrongID := c
			wrongID.SessionID = "different"
			CheckLocal(&wrongID, home, empty)
			if wrongID.Unsupported == "" {
				t.Fatal("accepted unknown ID")
			}
		})
	}
}

func TestDisplayNameFitsHubLimit(t *testing.T) {
	name := DisplayName(strings.Repeat("会话", 40) + "\n next")
	if len(name) > 80 || strings.Contains(name, "\n") || !utf8.ValidString(name) {
		t.Fatal(name)
	}
}
