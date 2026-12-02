package claude

func liveEnvKey(key string) string             { return key }
func livePolicyDir(_ map[string]string) string { return "/Library/Application Support/ClaudeCode" }
