package claude

import "path/filepath"

func liveEnvKey(key string) string             { return key }
func livePolicyDir(_ map[string]string) string { return "/Library/Application Support/ClaudeCode" }

// Keychain generations detect token replacement without reading credential data.
// Include WAL files because keychain writes need not update the main DB at once.
func liveCredentialFiles(env map[string]string) []string {
	root := filepath.Join(env["HOME"], "Library", "Keychains")
	files := []string{filepath.Join(root, "login.keychain-db"), filepath.Join(root, "login.keychain"), filepath.Join(root, "login.keychain-db-wal")}
	nested, _ := filepath.Glob(filepath.Join(root, "*", "keychain-2.db*"))
	return append(files, nested...)
}
