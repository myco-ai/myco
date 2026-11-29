package harness

import (
	"os"
	"os/exec"
	"path/filepath"
)

// AgentBinaryNames includes official executable aliases without treating a
// protocol adapter as an alias for the native CLI.
func AgentBinaryNames(binary string) []string {
	switch binary {
	case "qodercli":
		return []string{"qodercli", "qoder"}
	case "cursor-agent":
		return []string{"cursor-agent", "agent"}
	default:
		return []string{binary}
	}
}

// ResolveAgentBinary preserves explicit overrides and canonical PATH precedence.
// CodeBuddy also ships inside WorkBuddy without a PATH entry on desktop installs.
func ResolveAgentBinary(binary string) string {
	if names := AgentBinaryNames(binary); len(names) > 1 || binary == "opencode" || binary == "kiro-cli" || binary == "agy" {
		for _, name := range names {
			if p, err := exec.LookPath(name); err == nil {
				return p
			}
		}
		// A desktop or service may not inherit the installer's PATH changes.
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return binary
		}
		for _, name := range names {
			for _, dir := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".cursor", "bin"), filepath.Join(home, "AppData", "Local", "agy", "bin")} {
				if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
					return p
				}
			}
		}
		return binary
	}
	if binary != "codebuddy" {
		return binary
	}
	if p, err := exec.LookPath(binary); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range WorkBuddyBinaries(home) {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && bundledExecutable(st) {
			return p
		}
	}
	return binary
}
