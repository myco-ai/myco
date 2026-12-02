package sessionimport

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

// CheckLocal verifies the native transcript's identity and folder in the CLI's
// configured home. It never reads account settings or source-app credentials.
func CheckLocal(c *Conversation, home string, getenv func(string) string) {
	if c.Unsupported != "" {
		return
	}
	var roots []string
	var relative string
	if c.Harness == "codex" {
		roots = []string{filepath.Join(home, ".codex")}
		if configured := getenv("CODEX_HOME"); configured != "" {
			roots = []string{configured}
		}
		relative = filepath.Join("sessions", "*", "*", "*", "*"+c.SessionID+".jsonl")
	} else {
		roots = []string{filepath.Join(home, ".claude"), filepath.Join(home, ".config", "claude")}
		if configured := getenv("CLAUDE_CONFIG_DIR"); configured != "" {
			roots = []string{configured}
		}
		relative = filepath.Join("projects", "*", c.SessionID+".jsonl")
	}
	for _, root := range roots {
		paths, _ := filepath.Glob(filepath.Join(root, relative))
		for _, p := range paths {
			if matchingTranscript(p, *c) {
				return
			}
		}
	}
	c.Unsupported = "The native CLI transcript and working folder could not be verified in this computer's configured session directories. Remote and app-managed account homes are not imported."
	c.Forkable = false
}

func matchingTranscript(path string, c Conversation) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return false
	}
	// Native session metadata is near the beginning. Bound the read and discard
	// all message fields; a filename alone does not prove the selected folder.
	scan := bufio.NewScanner(io.LimitReader(f, 1<<20))
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		var row struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			Cwd       string `json:"cwd"`
			Payload   struct {
				ID  string `json:"id"`
				Cwd string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(scan.Bytes(), &row) != nil {
			continue
		}
		id, cwd := row.SessionID, row.Cwd
		if c.Harness == "codex" {
			if row.Type != "session_meta" {
				continue
			}
			id, cwd = row.Payload.ID, row.Payload.Cwd
		}
		if id == c.SessionID && cwd != "" {
			return filepath.Clean(cwd) == filepath.Clean(c.Workdir)
		}
	}
	return false
}
