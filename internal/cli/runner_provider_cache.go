package cli

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/myco-ai/myco/internal/provider"
)

// Cache parsed provider material while its actual local sources are unchanged.
// Stat the WAL as well as the DB: a cc-switch edit need not checkpoint the DB.
// The profile itself is still read every turn, and max_access is never cached.
func cachedProviderResolver(cli string) func(string, string) providerChoice {
	var mu sync.Mutex
	var priorKey string
	var priorFiles []os.FileInfo
	var prior providerChoice
	ready := false
	return func(ref, envFile string) providerChoice {
		mu.Lock()
		defer mu.Unlock()
		home, _ := os.UserHomeDir()
		cd := os.Getenv("CLAUDE_CONFIG_DIR")
		if cd == "" {
			cd = filepath.Join(home, ".claude")
		}
		cx := os.Getenv("CODEX_HOME")
		if cx == "" {
			cx = filepath.Join(home, ".codex")
		}
		pd := provider.Dir()
		paths := []string{envFile, filepath.Join(pd, "cc-switch.db"), filepath.Join(pd, "cc-switch.db-wal"), filepath.Join(pd, "config.json"), filepath.Join(cd, "settings.json"), filepath.Join(cx, "config.toml")}
		parts := append([]string{ref, cli}, paths...)
		for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL", "OPENAI_BASE_URL"} {
			parts = append(parts, os.Getenv(k))
		}
		key := strings.Join(parts, "\x00")
		files := make([]os.FileInfo, len(paths))
		same := ready && key == priorKey
		for i, path := range paths {
			if path == "" {
				continue
			}
			f, err := os.Stat(path)
			files[i] = f
			if err != nil && !os.IsNotExist(err) {
				same = false
			}
			if !ready {
				continue
			}
			old := priorFiles[i]
			if (f == nil) != (old == nil) {
				same = false
				continue
			}
			if f != nil && (!os.SameFile(f, old) || f.ModTime() != old.ModTime() || f.Size() != old.Size() || f.Mode() != old.Mode()) {
				same = false
			}
		}
		if same {
			return prior
		}
		ch := resolveProvider(cli, ref, envFile)
		prior, priorFiles, priorKey, ready = ch, files, key, true
		return ch
	}
}
