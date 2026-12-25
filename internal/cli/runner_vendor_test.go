package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/testutil"
)

// A machine whose Claude Code settings point at DeepSeek reports claude →
// api.deepseek.com with the models its settings name, never the key.
func TestMachineCLIProvidersThirdPartyClaude(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"env":{"ANTHROPIC_BASE_URL":"https://api.deepseek.com/anthropic","ANTHROPIC_AUTH_TOKEN":"sk-demo-secret-value","ANTHROPIC_MODEL":"deepseek-chat","ANTHROPIC_DEFAULT_OPUS_MODEL":"deepseek-reasoner"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(string) string { return "" }
	ps := machineCLIProviders(filepath.Join(home, ".myco"), home, getenv)
	if len(ps) != 2 || ps[0].CLI != "claude" || ps[0].Vendor != "api.deepseek.com" || ps[1].CLI != "codex" || ps[1].Vendor != "openai" {
		t.Fatalf("providers: %+v", ps)
	}
	if !slices.Contains(ps[0].Models, "deepseek-chat") || !slices.Contains(ps[0].Models, "deepseek-reasoner") || slices.Contains(ps[0].Models, "opus") {
		t.Fatalf("models: %v", ps[0].Models)
	}
	for _, p := range ps {
		for _, m := range append([]string{p.Vendor}, p.Models...) {
			if strings.Contains(m, "secret") || strings.Contains(m, "/") {
				t.Fatalf("leaked %q", m)
			}
		}
	}
	// Signed in to Anthropic itself: official, no list.
	os.Remove(filepath.Join(home, ".claude", "settings.json"))
	ps = machineCLIProviders(filepath.Join(home, ".myco"), home, getenv)
	if ps[0].Vendor != "anthropic" || len(ps[0].Models) != 0 {
		t.Fatalf("official: %+v", ps[0])
	}
}

func TestRuntimeVendor(t *testing.T) {
	if runtimeVendor("claude", providerChoice{host: "api.deepseek.com:443"}) != "api.deepseek.com" ||
		runtimeVendor("claude", providerChoice{}) != "anthropic" ||
		runtimeVendor("codex", providerChoice{}) != "openai" ||
		runtimeVendor("opencode", providerChoice{host: "x.example.com"}) != "" ||
		runtimeVendor("machine", providerChoice{}) != "" {
		t.Fatal("vendor")
	}
}
