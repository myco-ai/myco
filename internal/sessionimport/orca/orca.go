// Package orca detects Orca without opening its profile documents, which mix
// account settings and credentials with UI state. Import stays disabled until
// its split-domain and remote-host session ownership can be verified safely.
package orca

import (
	"github.com/myco-ai/myco/internal/sessionimport/source"
	"os"
	"path/filepath"
)

const Unavailable = "Orca conversation import is not supported yet: its profile and remote-host session layout cannot be resumed safely. Use local session discovery for Claude Code or Codex sessions on this computer."

func Discover(home string) []source.Store {
	roots := []string{filepath.Join(home, "Library", "Application Support", "orca"), filepath.Join(home, "Library", "Application Support", "Orca"), filepath.Join(home, ".config", "orca"), filepath.Join(home, "AppData", "Roaming", "orca")}
	var out []source.Store
	for _, p := range roots {
		if st, e := os.Stat(p); e == nil && st.IsDir() {
			out = append(out, source.Store{Source: "orca", Path: p, Unsupported: Unavailable})
			break
		}
	}
	return out
}
