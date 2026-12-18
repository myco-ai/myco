package console

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/provider"
)

// claudeAliases are Claude Code's own model names, which work on every
// account (each takes --effort); the App names them itself. Full names
// (claude-...) work too.
var claudeAliases = []api.RuntimeModel{{ID: "fable"}, {ID: "opus"}, {ID: "sonnet"}, {ID: "haiku"}, {ID: "opusplan"}}

// claudeModelVars are the settings that name the models Claude Code uses
// on another vendor (from its environment or ~/.claude/settings.json).
var claudeModelVars = []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"}

// claudeModels are the models a Claude Code session here may be started
// with: its aliases, the models its settings name, and, on another vendor,
// that vendor's list as a runner here last read it (no request is made:
// the inventory must not wait on the network or use the key).
func claudeModels(home string, env map[string]string) []api.RuntimeModel {
	efforts := domain.Efforts["claude"]
	var out []api.RuntimeModel
	seen := map[string]bool{}
	add := func(m api.RuntimeModel) {
		m.ID = strings.TrimSpace(m.ID)
		if m.ID == "" || seen[m.ID] || len(out) >= domain.MaxRuntimeModels {
			return
		}
		seen[m.ID] = true
		if m.Efforts == nil {
			m.Efforts = efforts
		}
		out = append(out, m)
	}
	for _, m := range claudeAliases {
		add(m)
	}
	vars := provider.ClaudeVars(home, env, nil)
	for _, k := range claudeModelVars {
		add(api.RuntimeModel{ID: vars[k]})
	}
	if ep, ok := provider.ClaudeEndpointOf(vars); ok {
		cache := &provider.ModelCache{Dir: filepath.Join(home, ".myco", "state", "models")}
		if l, ok := cache.Cached(ep); ok {
			for _, m := range l.Models {
				add(api.RuntimeModel{ID: m.ID, Name: m.Name})
			}
		}
	}
	return out
}

// claudeEnv is this process's Claude Code settings, as a session started
// here inherits them.
func claudeEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && (strings.HasPrefix(k, "ANTHROPIC_") || strings.HasPrefix(k, "CLAUDE_")) {
			env[k] = v
		}
	}
	return env
}

// openCodeModels asks OpenCode which models it can use here ("opencode
// models": one provider/model per line).
func (l *Local) openCodeModels(ctx context.Context, path string) []api.RuntimeModel {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := l.runAgent(c, path, "models")
	if err != nil {
		return nil
	}
	return parseOpenCodeModels(string(out))
}

func parseOpenCodeModels(out string) []api.RuntimeModel {
	var ms []api.RuntimeModel
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		id := strings.TrimSpace(line)
		// provider/model, nothing else (no banners, warnings or tables).
		if id == "" || strings.ContainsAny(id, " \t") || !strings.Contains(id, "/") || len(id) > 80 || seen[id] {
			continue
		}
		seen[id] = true
		ms = append(ms, api.RuntimeModel{ID: id})
		if len(ms) == domain.MaxRuntimeModels {
			break
		}
	}
	return ms
}
