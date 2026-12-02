package claude

import (
	"path/filepath"
	"strings"
)

func liveEnvKey(key string) string { return strings.ToUpper(key) }
func livePolicyDir(env map[string]string) string {
	return filepath.Join(firstOf(env["PROGRAMFILES"], `C:\Program Files`), "ClaudeCode")
}

func liveCredentialFiles(_ map[string]string) []string { return nil }
