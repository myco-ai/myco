package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// A Claude Code that goes through DeepSeek says "claude" and may even be
// set to "opus": picking by --model opus must not take it for Anthropic's.
func TestAgentPickModelProvider(t *testing.T) {
	now := time.Now()
	room := &domain.Quota{At: now, Windows: []domain.QuotaWindow{{Used: .2}}}
	deepseek := domain.EncodeModels([]domain.RuntimeModel{{ID: "deepseek-chat"}, {ID: "deepseek-reasoner"}})
	agents := []*domain.Agent{
		{Name: "wsl-a", Runtime: domain.Runtime{CLI: "claude", Model: "opus", ProviderVendor: "api.deepseek.com", Models: deepseek, Quota: room}},
		{Name: "wsl-b", Runtime: domain.Runtime{CLI: "claude", Model: "opus", ProviderHost: "api.deepseek.com:443", Quota: room}},
		{Name: "cloud", Binding: domain.Binding{Harness: "claude-cloud"}, Runtime: domain.Runtime{Model: "claude-opus-4-1"}},
		{Name: "legacy", Runtime: domain.Runtime{CLI: "claude", Model: "opus"}},
	}
	states := map[domain.AgentName]AgentOverview{"wsl-a": {Online: true}, "wsl-b": {Online: true}, "cloud": {Online: true}, "legacy": {Online: true}}
	out, err := PickAgents(agents, states, &api.AgentStatsList{}, PickFilter{Model: "opus"}, now)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]api.AgentPick{}
	var order []string
	for _, c := range out.Candidates {
		by[c.Name] = c
		order = append(order, c.Name)
	}
	if a := by["wsl-a"]; !a.ModelUnavailable || a.ModelFit || !a.ThirdParty || a.ProviderLabel != "claude → api.deepseek.com" || !slices.Equal(a.AvailableModels, []string{"deepseek-chat", "deepseek-reasoner"}) || !strings.Contains(a.Reason, "model_unavailable=true") {
		t.Fatalf("wsl-a: %+v", a)
	}
	if b := by["wsl-b"]; !b.ModelUnavailable || b.Provider != "api.deepseek.com" {
		t.Fatalf("older runner with a host: %+v", b)
	}
	if c := by["cloud"]; c.ModelUnavailable || !c.ModelFit || c.Provider != "anthropic" || c.ThirdParty {
		t.Fatalf("cloud: %+v", c)
	}
	if l := by["legacy"]; l.ModelUnavailable || l.Provider != "" {
		t.Fatalf("unknown provider must not be refused: %+v", l)
	}
	// A model that is not there ranks last, whatever its quota.
	if !slices.Equal(order, []string{"cloud", "legacy", "wsl-a", "wsl-b"}) {
		t.Fatalf("order: %v", order)
	}
	strict, err := PickAgents(agents, states, &api.AgentStatsList{}, PickFilter{Model: "opus", Strict: true}, now)
	if err != nil || slices.ContainsFunc(strict.Candidates, func(c api.AgentPick) bool { return c.ModelUnavailable }) {
		t.Fatalf("strict kept an unavailable model: %+v %v", strict, err)
	}

	// Only DeepSeek agents match: model_unavailable, naming what they have.
	_, err = PickAgents(agents[:2], states, &api.AgentStatsList{}, PickFilter{Model: "opus"}, now)
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != domain.CodeModelUnavailable || !strings.Contains(de.Message, "wsl-a (claude → api.deepseek.com; models: deepseek-chat, deepseek-reasoner)") || !strings.Contains(de.Message, "wsl-b (claude → api.deepseek.com; models unknown)") {
		t.Fatalf("all unavailable: %v", err)
	}
	// Their own model is there.
	if _, err := PickAgents(agents[:1], states, &api.AgentStatsList{}, PickFilter{Model: "deepseek"}, now); err != nil {
		t.Fatal(err)
	}
	// RankAgents keeps its old shape: the list, no error.
	if out := RankAgents(agents[:2], states, &api.AgentStatsList{}, PickFilter{Model: "opus"}, now); len(out.Candidates) != 2 {
		t.Fatal(out)
	}
}

// Used-up quota says when it comes back, and the one back sooner ranks
// first; quota nobody refreshed for an hour is unknown, not used up.
func TestAgentPickQuotaRecovery(t *testing.T) {
	now := time.Now()
	soon, later := now.Add(30*time.Minute), now.Add(5*time.Hour)
	blocked := func(at time.Time, reset *time.Time) *domain.Quota {
		return &domain.Quota{At: at, Windows: []domain.QuotaWindow{{Name: "five_hour", Used: 1, Status: "rejected", ResetsAt: reset}}}
	}
	agents := []*domain.Agent{
		{Name: "a-later", Runtime: domain.Runtime{Quota: blocked(now, &later)}},
		{Name: "b-never", Runtime: domain.Runtime{Quota: blocked(now, nil)}},
		{Name: "c-soon", Runtime: domain.Runtime{Quota: blocked(now, &soon)}},
		{Name: "d-stale", Runtime: domain.Runtime{Quota: blocked(now.Add(-61*time.Minute), &soon)}},
	}
	states := map[domain.AgentName]AgentOverview{"a-later": {Online: true}, "b-never": {Online: true}, "c-soon": {Online: true}, "d-stale": {Online: true}}
	out := RankAgents(agents, states, &api.AgentStatsList{}, PickFilter{}, now)
	var order []string
	for _, c := range out.Candidates {
		order = append(order, c.Name)
	}
	if !slices.Equal(order, []string{"d-stale", "c-soon", "a-later", "b-never"}) {
		t.Fatalf("order = %v", order)
	}
	c := out.Candidates[1]
	if c.QuotaRecoversAt == nil || !c.QuotaRecoversAt.Equal(soon) || *c.QuotaRecoversInSeconds != 1800 || !strings.Contains(c.Reason, "recovers_in=30m0s") {
		t.Fatalf("recovery: %+v", c)
	}
	if d := out.Candidates[0]; d.Quota != "unknown" || d.QuotaRecoversAt != nil || d.Score != 95 {
		t.Fatalf("an hour-old quota is unknown (score -5): %+v", d)
	}
}

func TestCheckSpawnModel(t *testing.T) {
	node := &domain.Agent{Name: "wsl-machine", Binding: domain.Binding{Harness: "machine"}, MachineID: "m1",
		Runtime: domain.Runtime{CLIProviders: domain.EncodeCLIProviders([]domain.CLIProvider{
			{CLI: "claude", Vendor: "api.deepseek.com", Models: []string{"deepseek-chat"}},
			{CLI: "codex", Vendor: "openai"},
		})}}
	var de *domain.Error
	err := checkSpawnModel(node, domain.TypeTask, `{"cli":"claude","dir":"~/x","model":"opus"}`)
	if !errors.As(err, &de) || de.Code != domain.CodeModelUnavailable || !strings.Contains(de.Message, "deepseek-chat") {
		t.Fatalf("opus on DeepSeek: %v", err)
	}
	for _, body := range []string{
		`{"cli":"claude","dir":"~/x"}`,                               // no model: the CLI's default
		`{"cli":"claude","dir":"~/x","model":"deepseek-chat"}`,       // there
		`{"cli":"codex","dir":"~/x","model":"gpt-5"}`,                // official
		`{"cli":"opencode","dir":"~/x","model":"opus"}`,              // not reported
		`{"cli":"claude","model":"opus","provider_ref":{"id":"p1"}}`, // a provider chosen for it
		`not json`,
	} {
		if err := checkSpawnModel(node, domain.TypeTask, body); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	if err := checkSpawnModel(node, domain.TypeReply, `{"cli":"claude","model":"opus"}`); err != nil {
		t.Fatal("a reply is not a spawn")
	}
	old := &domain.Agent{Name: "old-machine", Binding: domain.Binding{Harness: "machine"}, MachineID: "m2"}
	if err := checkSpawnModel(old, domain.TypeTask, `{"cli":"claude","model":"opus"}`); err != nil {
		t.Fatal("a machine that predates the report must not refuse")
	}
}
