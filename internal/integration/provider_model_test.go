package integration_test

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

// Two Claude Code agents on a WSL machine really go through DeepSeek. The
// roster and agent pick say so, picking by --model opus among them is
// refused, and so is starting a new opus agent on that machine; an older
// runner that never said its provider is never refused.
func TestThirdPartyProviderBlocksModelMismatch(t *testing.T) {
	c := ctx(t)
	h := startHub(t, ":memory:", app.DefaultMessagePolicy())
	admin := h.admin()
	deepseek := []api.RuntimeModel{{ID: "deepseek-chat"}, {ID: "deepseek-reasoner"}}
	for _, name := range []string{"wsl-a", "wsl-b"} {
		a := h.client(h.register(api.RegisterRequest{Name: name, Labels: []string{"wsl"}, Binding: api.Binding{Harness: "claude", SessionID: name}}))
		if err := a.ReportRuntime(c, api.Runtime{CLI: "claude", Model: "opus", ProviderHost: "api.deepseek.com", ProviderVendor: "api.deepseek.com", Models: deepseek, ModelsFrom: "provider"}); err != nil {
			t.Fatal(err)
		}
	}
	h.register(api.RegisterRequest{Name: "cloud", Binding: api.Binding{Harness: "claude-cloud", SessionID: "cloud"}})
	legacy := h.client(h.register(api.RegisterRequest{Name: "legacy", Binding: api.Binding{Harness: "claude", SessionID: "legacy"}}))
	if err := legacy.ReportRuntime(c, api.Runtime{CLI: "claude", Model: "opus"}); err != nil {
		t.Fatal(err)
	}

	roster, err := admin.Roster(c, "")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]api.RosterMember{}
	for _, m := range roster.Members {
		by[m.Name] = m
	}
	if m := by["wsl-a"]; !m.ThirdParty || m.Provider != "api.deepseek.com" || m.ProviderLabel != "claude → api.deepseek.com" || len(m.Models) != 2 {
		t.Fatalf("roster wsl-a: %+v", m)
	}
	if m := by["cloud"]; m.ThirdParty || m.Provider != "anthropic" {
		t.Fatalf("roster cloud: %+v", m)
	}
	if m := by["legacy"]; m.Provider != "" || m.ThirdParty {
		t.Fatalf("roster legacy: %+v", m)
	}

	// With an agent whose provider is unknown, nothing is refused; the
	// DeepSeek agents rank last and say why.
	pick, err := admin.PickAgents(c, client.AgentPickFilter{CLI: "claude", Model: "opus", Count: 10})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(pick.Candidates); n != 3 || pick.Candidates[0].Name != "legacy" || !pick.Candidates[1].ModelUnavailable || pick.Candidates[1].ProviderLabel != "claude → api.deepseek.com" {
		t.Fatalf("pick: %+v", pick.Candidates)
	}
	// Among the DeepSeek agents only, opus is not there: model_unavailable,
	// with what they have.
	_, err = admin.PickAgents(c, client.AgentPickFilter{Skill: "wsl", Model: "opus"})
	if e, ok := client.AsError(err); !ok || e.Code != "model_unavailable" || e.Status != 422 || !strings.Contains(e.Message, "deepseek-chat") {
		t.Fatalf("pick opus on DeepSeek: %v", err)
	}
	if _, err := admin.PickAgents(c, client.AgentPickFilter{Skill: "wsl", Model: "deepseek"}); err != nil {
		t.Fatal(err)
	}

	// Starting an agent there: the machine node said what claude goes
	// through. opus is refused at the Hub; DeepSeek's own model is not.
	sender := h.client(h.register(api.RegisterRequest{Name: "coord"}))
	node := h.client(h.register(api.RegisterRequest{Name: "wsl-machine", AllowFrom: []string{"coord"}, Binding: api.Binding{Harness: "machine", SessionID: "wsl-machine"}}))
	if err := node.ReportRuntime(c, api.Runtime{CLI: "machine", CLIProviders: []api.CLIProvider{{CLI: "claude", Vendor: "api.deepseek.com", Models: []string{"deepseek-chat"}}, {CLI: "codex", Vendor: "openai"}}}); err != nil {
		t.Fatal(err)
	}
	ag, err := admin.GetAgent(c, "wsl-machine")
	if err != nil || ag.Runtime == nil || len(ag.Runtime.CLIProviders) != 2 {
		t.Fatalf("machine providers not kept: %+v %v", ag, err)
	}
	_, err = sender.Send(c, api.SendRequest{To: "wsl-machine", Type: "task", Body: `{"cli":"claude","dir":"~/app","model":"opus"}`}, false)
	if e, ok := client.AsError(err); !ok || e.Code != "model_unavailable" || !strings.Contains(e.Message, "claude on wsl-machine goes through api.deepseek.com") || !strings.Contains(e.Message, "deepseek-chat") {
		t.Fatalf("spawn opus: %v", err)
	}
	for _, body := range []string{`{"cli":"claude","dir":"~/app","model":"deepseek-chat"}`, `{"cli":"codex","dir":"~/app","model":"gpt-5"}`, `{"cli":"claude","dir":"~/app"}`} {
		if _, err := sender.Send(c, api.SendRequest{To: "wsl-machine", Type: "task", Body: body}, false); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
	}
	// A machine whose runner predates the report: not refused.
	h.register(api.RegisterRequest{Name: "old-machine", AllowFrom: []string{"coord"}, Binding: api.Binding{Harness: "machine", SessionID: "old-machine"}})
	if _, err := sender.Send(c, api.SendRequest{To: "old-machine", Type: "task", Body: `{"cli":"claude","dir":"~/app","model":"opus"}`}, false); err != nil {
		t.Fatal(err)
	}
}

// A used-up quota is kept with when it resets: the roster and agent pick
// say when the agent is back, and the one back sooner ranks first.
func TestQuotaRecoveryInRosterAndPick(t *testing.T) {
	c := ctx(t)
	h := startHub(t, ":memory:", app.DefaultMessagePolicy())
	admin := h.admin()
	now := time.Now().UTC().Truncate(time.Second)
	for name, reset := range map[string]time.Duration{"codex-soon": 20 * time.Minute, "codex-later": 9 * time.Hour} {
		a := h.client(h.register(api.RegisterRequest{Name: name, Labels: []string{"codex"}, Binding: api.Binding{Harness: "codex", SessionID: name}}))
		at := now.Add(reset)
		q := api.Quota{Source: "codex", Provider: "codex", Status: "ok", At: now, CheckedAt: now, Windows: []api.QuotaWindow{{Name: "primary", Used: 1, Status: "rejected", ResetsAt: &at}}}
		if err := a.ReportRuntime(c, api.Runtime{CLI: "codex", Quota: &q}); err != nil {
			t.Fatal(err)
		}
	}
	roster, err := admin.Roster(c, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range roster.Members {
		if m.Quota.Availability != "blocked" || m.Quota.RecoversAt == nil {
			t.Fatalf("roster %s: %+v", m.Name, m.Quota)
		}
	}
	pick, err := admin.PickAgents(c, client.AgentPickFilter{Skill: "codex", Count: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(pick.Candidates) != 2 || pick.Candidates[0].Name != "codex-soon" || pick.Candidates[0].QuotaRecoversAt == nil ||
		!pick.Candidates[0].QuotaRecoversAt.Equal(now.Add(20*time.Minute)) || *pick.Candidates[0].QuotaRecoversInSeconds > 1200 {
		t.Fatalf("pick: %+v", pick.Candidates)
	}
}
