package codex

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

func TestAsideUsesEphemeralIsolatedFork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native isolated Codex asides are qualified on macOS/Linux only")
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "source")
	source := filepath.Join(home, "sessions", "2026", "12", "01", "rollout-fixture-source.jsonl")
	if e := os.MkdirAll(filepath.Dir(source), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(source, []byte("{\"type\":\"session_meta\"}\nunfinished"), 0600); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[{"slug":"fixture","apply_patch_tool_type":"freeform"}]}`), 0600)
	log := filepath.Join(dir, "rpc.jsonl")
	t.Setenv("TEST_CODEX_LOG", log)
	t.Setenv("MYCO_TOKEN", "must-not-inherit")
	t.Setenv("MYCO_MESSAGE_ID", "must-not-inherit")
	t.Setenv("CODEX_HOME", home)
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	h, _ := New(harness.Options{Binary: exe})
	c := h.(*codex)
	c.asideGuard = func(context.Context, string, []string) ([]string, error) { return nil, nil }
	t.Cleanup(c.Close)
	var observed []string
	res, e := c.RunAside(context.Background(), harness.Request{Model: "fixture", SessionID: "source", Fork: true, Workdir: dir, Env: []string{"CODEX_HOME=" + home}, Prompt: "private question", OnEvent: func(ev harness.Event) { observed = append(observed, ev.Kind) }})
	if e != nil || res.Output != "hello world" || res.SessionID == "source" {
		t.Fatalf("%+v %v", res, e)
	}
	raw, e := os.ReadFile(log)
	if e != nil {
		t.Fatal(e)
	}
	forked := false
	privateCwd := ""
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row struct {
			Method         string `json:"method"`
			Message, Token string
			Params         map[string]json.RawMessage `json:"params"`
		}
		if e = json.Unmarshal([]byte(line), &row); e != nil {
			t.Fatal(e)
		}
		if row.Method == "exec" {
			t.Fatal("unsafe exec fallback")
		}
		if row.Message != "" || row.Token != "" {
			t.Fatal("inherited task context")
		}
		if row.Method == "thread/fork" {
			forked = true
			_ = json.Unmarshal(row.Params["cwd"], &privateCwd)
			var config map[string]any
			if json.Unmarshal(row.Params["config"], &config) != nil {
				t.Fatal("missing isolated config")
			}
			for _, feature := range asideDisabledFeatures {
				if v, ok := config["features."+feature]; !ok || v != false {
					t.Fatalf("tool capability not disabled: %s", feature)
				}
			}
			if string(row.Params["sandbox"]) != `"read-only"` || string(row.Params["approvalPolicy"]) != `"never"` {
				t.Fatal("fork policy not read-only")
			}
			if string(row.Params["ephemeral"]) != "true" {
				t.Fatal("persistent fork")
			}
		}
	}
	if privateCwd == "" {
		t.Fatal("no isolated cwd")
	}
	if _, e := os.Stat(privateCwd); !os.IsNotExist(e) {
		t.Fatal("private fork directory was not discarded")
	}
	if !forked {
		t.Fatal("fork missing")
	}
	for _, kind := range observed {
		if kind != "usage" && kind != "quota" {
			t.Fatalf("content event leaked: %s", kind)
		}
	}
	after, e := os.ReadFile(source)
	if e != nil || string(after) != "{\"type\":\"session_meta\"}\nunfinished" {
		t.Fatal("source was modified")
	}
}

func TestAsideProviderOverridesCannotInstallHelpers(t *testing.T) {
	config, e := asideModelConfig(map[string]any{"hooks": map[string]any{"Stop": "never"}, "model_provider": "old"}, &harness.ProviderSettings{ConfigArgs: []string{"-c", `model_provider="private"`, "-c", `model_providers.private={name="Private",base_url="https://provider.example",env_key="MYCO_CODEX_API_KEY",credential_process="never",experimental_bearer_token_command="never",requires_openai_auth=false}`}})
	if e != nil {
		t.Fatal(e)
	}
	providers := config["model_providers"].(map[string]any)
	provider := providers["private"].(map[string]any)
	if config["model_provider"] != "private" || config["hooks"] != nil || provider["env_key"] != "MYCO_CODEX_API_KEY" || provider["credential_process"] != nil || provider["experimental_bearer_token_command"] != nil {
		t.Fatal("unsafe provider config")
	}
	env := harness.AsideEnvironment([]string{"MYCO_TOKEN=never", "MYCO_CODEX_API_KEY=model-credential", "MYCO_MESSAGE_ID=never"})
	if len(env) != 1 || !strings.HasPrefix(env[0], "MYCO_CODEX_API_KEY=") {
		t.Fatal("provider credential lost or task credential retained")
	}
}

func TestAsideRejectsManagedToolsBeforeFork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native isolated asides unsupported")
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	path := filepath.Join(home, "sessions", "2026", "12", "01", "rollout-source.jsonl")
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte("{}\n"), 0600); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[{"slug":"fixture","apply_patch_tool_type":"freeform"}]}`), 0600)
	log := filepath.Join(dir, "rpc.jsonl")
	t.Setenv("CODEX_HOME", home)
	t.Setenv("TEST_CODEX_LOG", log)
	t.Setenv("TEST_CODEX_MANAGED_ASIDE", "1")
	exe, _ := os.Executable()
	h, _ := New(harness.Options{Binary: exe})
	c := h.(*codex)
	c.asideGuard = func(context.Context, string, []string) ([]string, error) { return nil, nil }
	t.Cleanup(c.Close)
	if _, e := c.RunAside(context.Background(), harness.Request{Model: "fixture", SessionID: "source", Prompt: "private question", Env: []string{"CODEX_HOME=" + home}}); e == nil {
		t.Fatal("managed tools admitted")
	}
	raw, _ := os.ReadFile(log)
	for _, method := range []string{`"thread/fork"`, `"turn/start"`, `"exec"`} {
		if strings.Contains(string(raw), method) {
			t.Fatal("private question dispatched before policy check")
		}
	}
}

func TestAsideCatalogRemovesFileTools(t *testing.T) {
	p := filepath.Join(t.TempDir(), "models.json")
	_ = os.WriteFile(p, []byte(`{"models":[{"slug":"fixture","apply_patch_tool_type":"freeform","experimental_supported_tools":["read"],"supports_search_tool":true}]}`), 0600)
	raw, models, e := asideModelCatalog(p)
	if e != nil || !models["fixture"] {
		t.Fatal(e)
	}
	var v struct {
		Models []map[string]any `json:"models"`
	}
	_ = json.Unmarshal(raw, &v)
	if v.Models[0]["apply_patch_tool_type"] != nil || len(v.Models[0]["experimental_supported_tools"].([]any)) != 0 || v.Models[0]["supports_search_tool"] != false {
		t.Fatal("file tools remain")
	}
}
