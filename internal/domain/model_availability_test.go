package domain

import (
	"testing"
	"time"
)

func TestVendorFor(t *testing.T) {
	for _, c := range []struct{ cli, host, want string }{
		{"claude", "", VendorAnthropic},
		{"claude", "api.anthropic.com", VendorAnthropic},
		{"claude", "api.deepseek.com", "api.deepseek.com"},
		{"claude", "API.DeepSeek.com:443", "api.deepseek.com"},
		{"claude", "user:secret@gw.example.com:8443", "gw.example.com"},
		{"codex", "", VendorOpenAI},
		{"codex", "chatgpt.com", VendorOpenAI},
		{"codex", "api.moonshot.cn", "api.moonshot.cn"},
		{"opencode", "", ""},
	} {
		if got := VendorFor(c.cli, c.host); got != c.want {
			t.Errorf("VendorFor(%q, %q) = %q, want %q", c.cli, c.host, got, c.want)
		}
	}
	if NormalizeVendor("https://bad host/") != "" || NormalizeVendor("a/b?key=1") != "a" || NormalizeVendor("https://k:s@api.x.com:8443/v1") != "api.x.com" {
		t.Fatal("normalize kept a path, query or space")
	}
}

func TestAgentVendor(t *testing.T) {
	for _, c := range []struct {
		name string
		a    Agent
		want string
	}{
		{"reported", Agent{Runtime: Runtime{CLI: "claude", ProviderVendor: "api.deepseek.com"}}, "api.deepseek.com"},
		{"reported official host", Agent{Runtime: Runtime{CLI: "claude", ProviderVendor: "api.anthropic.com"}}, VendorAnthropic},
		{"older runner with a host", Agent{Runtime: Runtime{CLI: "claude", ProviderHost: "api.deepseek.com"}}, "api.deepseek.com"},
		{"older runner, machine sign-in: unknown", Agent{Runtime: Runtime{CLI: "claude"}}, ""},
		{"claude.ai cloud session", Agent{Binding: Binding{Harness: "claude-cloud"}}, VendorAnthropic},
		{"cloud session reported as inbox", Agent{Binding: Binding{Harness: "claude-cloud"}, Runtime: Runtime{CLI: "inbox"}}, VendorAnthropic},
	} {
		if got := AgentVendor(&c.a); got != c.want {
			t.Errorf("%s: AgentVendor = %q, want %q", c.name, got, c.want)
		}
	}
	if ProviderLabel("claude", "api.deepseek.com") != "claude → api.deepseek.com" || ProviderLabel("claude", VendorAnthropic) != "" {
		t.Fatal("label")
	}
}

func TestCheckModel(t *testing.T) {
	for _, c := range []struct {
		name, cli, vendor string
		models            []string
		want              string
		known, available  bool
	}{
		{"nothing asked", "claude", "api.deepseek.com", nil, "", false, true},
		{"unknown vendor never refuses", "claude", "", nil, "opus", false, true},
		{"official serves its own", "claude", VendorAnthropic, nil, "opus", true, true},
		{"third party without opus in its list", "claude", "api.deepseek.com", []string{"deepseek-chat", "deepseek-reasoner"}, "opus", true, false},
		{"third party that lists it (a gateway)", "claude", "gw.example.com", []string{"claude-opus-4-1"}, "opus", true, true},
		{"third party's own model", "claude", "api.deepseek.com", []string{"deepseek-chat"}, "deepseek", true, true},
		{"third party, list unknown, first-party name", "claude", "api.deepseek.com", nil, "opus", true, false},
		{"third party, list unknown, claude-* name", "claude", "api.deepseek.com", nil, "claude-opus-4-1", true, false},
		{"third party, list unknown, its own name left to the CLI", "claude", "api.deepseek.com", nil, "deepseek-chat", false, true},
		{"codex third party, gpt name", "codex", "api.moonshot.cn", nil, "gpt-5", true, false},
	} {
		v := CheckModel(c.cli, c.vendor, c.models, c.want)
		if v.Known != c.known || v.Available != c.available {
			t.Errorf("%s: %+v, want known=%t available=%t", c.name, v, c.known, c.available)
		}
	}
	err := ModelUnavailable("wsl-machine", "claude", CheckModel("claude", "api.deepseek.com", []string{"deepseek-reasoner", "deepseek-chat"}, "opus"), "opus")
	if err.Code != CodeModelUnavailable || err.Message != `claude on wsl-machine goes through api.deepseek.com, which has no model "opus" (models there: deepseek-chat, deepseek-reasoner)` {
		t.Fatalf("error: %v", err)
	}
}

func TestEncodeCLIProviders(t *testing.T) {
	raw := EncodeCLIProviders([]CLIProvider{{CLI: "claude", Vendor: "API.DeepSeek.com:443", Models: []string{"deepseek-chat", "", "bad\nname"}}, {CLI: "claude", Vendor: "x"}, {CLI: "codex", Vendor: ""}})
	r := Runtime{CLIProviders: raw}
	p, ok := r.CLIProviderOf("claude")
	if !ok || p.Vendor != "api.deepseek.com" || len(p.Models) != 1 || len(r.CLIProviderList()) != 1 {
		t.Fatalf("decoded %+v from %s", r.CLIProviderList(), raw)
	}
	if EncodeCLIProviders(nil) != "" {
		t.Fatal("empty")
	}
}

func TestQuotaRecoversAt(t *testing.T) {
	now := time.Unix(1800000000, 0)
	soon, later, past := now.Add(time.Hour), now.Add(6*time.Hour), now.Add(-time.Minute)
	q := &Quota{At: now, Windows: []QuotaWindow{
		{Name: "five_hour", Used: 1, Status: "rejected", ResetsAt: &soon},
		{Name: "seven_day", Used: 1, ResetsAt: &later},
		{Name: "old", Used: 1, Status: "rejected", ResetsAt: &past},
	}}
	if got := QuotaRecoversAt(q, now); !got.Equal(later) {
		t.Fatalf("recovers at %v, want the latest blocking reset %v", got, later)
	}
	if !QuotaRecoversAt(&Quota{At: now, Windows: []QuotaWindow{{Used: .5, ResetsAt: &soon}}}, now).IsZero() {
		t.Fatal("a quota with room has no recovery")
	}
	// An hour-old reading is unknown, not blocked.
	if !QuotaRecoversAt(&Quota{At: now.Add(-2 * time.Hour), Windows: q.Windows}, now).IsZero() {
		t.Fatal("stale quota recovers")
	}
}
