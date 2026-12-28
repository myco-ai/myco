package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/provider"
)

// Who actually serves an agent's model. A Claude Code whose
// ANTHROPIC_BASE_URL points at DeepSeek still runs as "claude"; the hub is
// told the vendor (anthropic, openai, or the third party's host name only:
// never a key, a path or a port) so that coordinators are not misled and
// work that needs a model the vendor lacks can be refused before it starts.

// runtimeVendor is the vendor of an agent CLI's run: "" for CLIs whose
// provider myco does not read.
func runtimeVendor(cli string, ch providerChoice) string {
	if _, ok := providerCLIs[cli]; !ok {
		return ""
	}
	return domain.VendorFor(cli, ch.host)
}

// claudeVendorModelVars name the models Claude Code uses on another vendor.
var claudeVendorModelVars = []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"}

// machineCLIProviders is what each agent CLI started on this computer
// would go through: its user settings and this process's environment, as
// a new session here inherits them. Models are a third party's list as a
// runner here last read it (no request: the key is never used for this),
// plus the models its settings name. Cheap: two small files.
func machineCLIProviders(mycoDir, home string, getenv func(string) string) []api.CLIProvider {
	cache := &provider.ModelCache{Dir: filepath.Join(mycoDir, "state", "models")}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && (strings.HasPrefix(k, "ANTHROPIC_") || strings.HasPrefix(k, "CLAUDE_")) {
			env[k] = getenv(k)
		}
	}
	var out []api.CLIProvider
	for _, cli := range []string{"claude", "codex"} {
		host, _ := provider.MachineEndpoint(home, cli, getenv)
		p := api.CLIProvider{CLI: cli, Vendor: domain.VendorFor(cli, host)}
		if domain.IsThirdParty(cli, p.Vendor) && cli == "claude" {
			vars := provider.ClaudeVars(home, env, nil)
			seen := map[string]bool{}
			add := func(id string) {
				if id = strings.TrimSpace(id); id != "" && !seen[id] && len(p.Models) < domain.MaxRuntimeModels {
					seen[id] = true
					p.Models = append(p.Models, id)
				}
			}
			for _, k := range claudeVendorModelVars {
				add(vars[k])
			}
			if ep, ok := provider.ClaudeEndpointOf(vars); ok {
				if l, ok := cache.Cached(ep); ok {
					for _, m := range l.Models {
						add(m.ID)
					}
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// forkModelWarning says, without refusing, when a copy of src cannot give
// the model the work needs: src goes through a third party that lacks want,
// or (with want empty) src's own model is a first-party name such as "opus"
// that the third party maps to one of its own. "" when nothing is known to
// be wrong (also for an unknown provider).
func forkModelWarning(src *api.Agent, want string) string {
	a := &domain.Agent{Binding: domain.Binding{Harness: src.Binding.Harness}}
	if rt := src.Runtime; rt != nil {
		var ms []domain.RuntimeModel
		for _, m := range rt.Models {
			ms = append(ms, domain.RuntimeModel{ID: m.ID})
		}
		a.Runtime = domain.Runtime{CLI: rt.CLI, Model: rt.Model, ProviderVendor: rt.ProviderVendor, ProviderHost: rt.ProviderHost, Models: domain.EncodeModels(ms)}
	}
	cli, vendor := domain.AgentCLI(a), domain.AgentVendor(a)
	if !domain.IsThirdParty(cli, vendor) {
		return ""
	}
	asked := strings.TrimSpace(want)
	if asked == "" {
		asked = a.Runtime.Model
	}
	v := domain.AgentModelVerdict(a, asked)
	if asked == "" || !v.Known || v.Available {
		return ""
	}
	have := "its models are unknown"
	if len(v.Models) > 0 {
		have = "models there: " + strings.Join(v.Models, ", ")
	}
	if want == "" {
		return fmt.Sprintf("%s runs %s → %s: its %q is served by %s, not by %s's own vendor (%s); copies run the same way", src.Name, cli, vendor, asked, vendor, cli, have)
	}
	return fmt.Sprintf("%s runs %s → %s, which has no model %q (%s); copies run the same way, so they cannot do work that needs it", src.Name, cli, vendor, asked, have)
}
