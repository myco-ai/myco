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
	t.Cleanup(c.Close)
	var observed []string
	res, e := c.RunAside(context.Background(), harness.Request{SessionID: "source", Fork: true, Workdir: dir, Env: []string{"CODEX_HOME=" + home}, Prompt: "private question", OnEvent: func(ev harness.Event) { observed = append(observed, ev.Kind) }})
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
