package app

import (
	"encoding/json"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
)

// checkSpawnModel refuses a request to start an agent with a model its
// computer does not have: a task to a machine node asking for cli with
// model, where the machine node reported that cli goes through a third
// party without that model (model_unavailable, listing what is there).
// Whatever the hub cannot tell passes: a sealed body, a provider chosen
// for the new agent (it decides the model), a machine whose runner
// predates the report, a model left to the CLI.
func checkSpawnModel(recipient *domain.Agent, typ domain.MessageType, body string) error {
	if typ != domain.TypeTask || recipient.Kind() != domain.KindMachine || domain.IsSealed(body) {
		return nil
	}
	var req struct {
		CLI               string          `json:"cli"`
		Model             string          `json:"model"`
		ProviderRef       json.RawMessage `json:"provider_ref"`
		ProviderEncrypted json.RawMessage `json:"provider_encrypted"`
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return nil
	}
	model := strings.TrimSpace(req.Model)
	if model == "" || req.CLI == "" || len(req.ProviderRef) > 0 && string(req.ProviderRef) != "null" ||
		len(req.ProviderEncrypted) > 0 && string(req.ProviderEncrypted) != "null" {
		return nil
	}
	p, ok := recipient.Runtime.CLIProviderOf(req.CLI)
	if !ok {
		return nil
	}
	v := domain.CheckModel(req.CLI, p.Vendor, p.Models, model)
	if !v.Known || v.Available {
		return nil
	}
	return domain.ModelUnavailable(string(recipient.Name), req.CLI, v, model)
}
