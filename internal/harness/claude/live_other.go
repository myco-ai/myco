//go:build !windows && !darwin

package claude

func liveEnvKey(key string) string             { return key }
func livePolicyDir(_ map[string]string) string { return "/etc/claude-code" }

func liveCredentialFiles(_ map[string]string) []string { return nil }
