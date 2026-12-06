package harness

import (
	"context"
	"os"
	"strings"
)

// AsideRunner is deliberately separate from Run: unsupported isolation must
// return an error, never fall back to the ordinary tool-enabled task path.
// Implementations fork the source, retain no output transcript, and emit only
// numeric usage/quota. They never acquire or stop the source session. Only
// ErrAsideUnsupported denotes a persistent installed-capability failure;
// source/configuration errors must remain request-local.
type AsideRunner interface {
	CheckAside(context.Context, Request) error
	RunAside(context.Context, Request) (Result, error)
}

// AsideEnvironment removes task routing and Hub messaging credentials.
// MYCO_CODEX_API_KEY is only the sealed model provider credential, not Hub auth.
// Tool isolation is enforced separately by each restricted aside implementation.
func AsideEnvironment(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "MYCO_") && !strings.HasPrefix(kv, "MYCO_CODEX_API_KEY=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// AsideProbeEnvironment is deliberately unrelated to a run's provider/profile.
// Capability commands have no reason to receive keys, task IDs or user config.
func AsideProbeEnvironment(home string) []string {
	out := []string{"HOME=" + home, "USERPROFILE=" + home, "CODEX_HOME=" + home, "CLAUDE_CONFIG_DIR=" + home}
	for _, k := range []string{"PATH", "PATHEXT", "SYSTEMROOT", "WINDIR", "LANG", "LC_ALL"} {
		if v := os.Getenv(k); v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}
