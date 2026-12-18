package cli

import (
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// checkSpawnEffort checks --effort against what the CLI takes at all; it
// needs nothing from the machine.
func checkSpawnEffort(cli, effort string) error {
	if effort == "" {
		return nil
	}
	all, ok := domain.Efforts[cli]
	if !ok {
		return errorf("invalid_argument", ExitUsage, "leave --effort out for "+cli, "%s takes no effort setting", cli)
	}
	if !slices.Contains(all, effort) {
		return errorf("invalid_argument", ExitUsage, "pass one of: "+strings.Join(all, ", "), "%s takes no effort %q", cli, effort)
	}
	return nil
}

// checkSpawnChoice checks --model and --effort against what the machine
// said it has (myco machine info), before anything starts there. Whether
// the CLI is installed stays the machine's own call (it refuses then).
func checkSpawnChoice(info *api.MachineInfo, machine, cli, model, effort string) error {
	var ai *api.MachineAI
	for i, a := range info.AIs {
		if a.CLI == cli {
			ai = &info.AIs[i]
		}
	}
	if ai == nil || ai.State == "missing" {
		return nil
	}
	var picked *api.RuntimeModel
	if model != "" && len(ai.Models) > 0 {
		for i, m := range ai.Models {
			if m.ID == model {
				picked = &ai.Models[i]
			}
		}
		if picked == nil && !(cli == "claude" && claudeFullName(model)) {
			ids := make([]string, len(ai.Models))
			for i, m := range ai.Models {
				ids[i] = m.ID
			}
			return errorf("invalid_argument", ExitUsage,
				"pick one of: "+strings.Join(ids, ", ")+" (or --skip-check if you know the CLI takes it)",
				"%s on %s does not list model %q", cli, machine, model)
		}
	}
	if effort != "" && picked != nil && len(picked.Efforts) > 0 && !slices.Contains(picked.Efforts, effort) {
		return errorf("invalid_argument", ExitUsage, "pass one of: "+strings.Join(picked.Efforts, ", "),
			"model %s on %s takes no effort %q", model, machine, effort)
	}
	return nil
}

// claudeFullName: a Claude Code model name it takes beyond its aliases
// (a full model name, default, or an alias with a context size such as
// opus[1m]).
func claudeFullName(m string) bool {
	m = strings.ToLower(m)
	if strings.HasPrefix(m, "claude-") || m == "default" || m == "best" {
		return true
	}
	base, _, ok := strings.Cut(m, "[")
	return ok && slices.Contains([]string{"fable", "opus", "sonnet", "haiku"}, base)
}
