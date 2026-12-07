package harness

import (
	"os"
	"path/filepath"
	"strings"
)

// AsideCredentialPaths includes default and profile-specific credential roots.
// Both lexical and canonical names are denied, including symlinked homes.
func AsideCredentialPaths(env []string) []string {
	home, _ := os.UserHomeDir()
	values := map[string]string{}
	for _, kv := range append(os.Environ(), env...) {
		k, v, _ := strings.Cut(kv, "=")
		values[k] = v
	}
	if values["HOME"] != "" {
		home = values["HOME"]
	}
	var paths []string
	for _, p := range []string{".myco", ".cc-switch", ".git-credentials", ".config/git/credentials", ".pypirc", ".cargo/credentials", ".cargo/credentials.toml", ".ssh", ".claude", ".claude.json", ".codex", ".aws", ".azure", ".kube", ".gnupg", ".netrc", ".npmrc", ".docker/config.json", ".config/gh", ".config/glab-cli", ".config/gcloud", "Library/Keychains"} {
		if home != "" {
			paths = append(paths, filepath.Join(home, p))
		}
	}
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "MYCO_CONFIG"} {
		if p := values[k]; p != "" {
			paths = append(paths, p)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		abs, e := filepath.Abs(p)
		if e != nil {
			continue
		}
		for _, s := range []string{abs, canonicalAsidePath(abs)} {
			if s != "" && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}
func canonicalAsidePath(p string) string {
	for current := p; ; current = filepath.Dir(current) {
		if resolved, e := filepath.EvalSymlinks(current); e == nil {
			rel, e := filepath.Rel(current, p)
			if e == nil {
				return filepath.Join(resolved, rel)
			}
		}
		if filepath.Dir(current) == current {
			return ""
		}
	}
}
