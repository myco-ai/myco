package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/myco-ai/myco/internal/harness"
)

// Asides use a disposable credential/config directory and an ephemeral native
// fork. No source process, ordinary exec fallback, task credentials, project
// customization, MCP, shell, plugins or other external tools are involved.
func (c *codex) CheckAside(ctx context.Context, req harness.Request) error {
	if len(c.opts.Args) != 0 {
		return harness.ErrAsideUnsupported
	}
	binary, e := exec.LookPath(c.opts.Binary)
	if e != nil {
		return harness.ErrAsideUnsupported
	}
	st, e := os.Stat(binary)
	if e != nil {
		return harness.ErrAsideUnsupported
	}
	key := "aside:" + binary + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(st.Size(), 10)
	if _, ok := c.nativeVersions.Load(key); ok {
		return nil
	}
	dir, e := os.MkdirTemp("", "myco-aside-schema-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	probeEnv := harness.AsideProbeEnvironment(dir)
	version, e := harness.Exec(ctx, harness.Process{Binary: binary, Args: []string{"--version"}, Workdir: dir, Env: probeEnv, CleanEnv: true, MaxOutput: 4096})
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return harness.ErrForkUnsupported
	}
	if !certifiedNativeVersion(runtime.GOOS, []byte(version.Stdout)) {
		return harness.ErrAsideUnsupported
	}
	_, e = harness.Exec(ctx, harness.Process{Binary: binary, Args: []string{"app-server", "generate-json-schema", "--out", dir}, Workdir: dir, Env: probeEnv, CleanEnv: true, MaxOutput: 32 << 10})
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return harness.ErrForkUnsupported
	}
	b, e := os.ReadFile(filepath.Join(dir, "v2", "ThreadForkParams.json"))
	if e != nil || !bytes.Contains(b, []byte(`"ephemeral"`)) {
		return harness.ErrAsideUnsupported
	}
	c.nativeVersions.Store(key, true)
	return nil
}

var asideDisabledFeatures = []string{"shell_tool", "unified_exec", "code_mode", "code_mode_host", "multi_agent", "multi_agent_v2", "apps", "plugins", "hooks", "browser_use", "browser_use_external", "browser_use_full_cdp_access", "computer_use", "in_app_browser", "in_app_local_automation", "image_generation", "view_image", "tool_search", "request_permissions_tool"}

func (c *codex) RunAside(ctx context.Context, req harness.Request) (harness.Result, error) {
	req.NativeApprovalPolicy = ""
	req.OnNativeApproval = nil
	if e := c.CheckAside(ctx, req); e != nil {
		return harness.Result{}, e
	}
	if req.SessionID == "" || strings.ContainsAny(req.SessionID, "/\\*?[]") {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	cfg, e := c.serverConfigMode(ctx, req, false)
	if e != nil {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	source := c.sessionPath(cfg.home, req.SessionID)
	if source == "" {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	home, e := os.MkdirTemp("", "myco-aside-")
	if e != nil {
		return harness.Result{}, e
	}
	defer os.RemoveAll(home)
	guard := c.asideGuard
	if guard == nil {
		guard = asideGuard
	}
	wrapper, e := guard(ctx, home, harness.AsideCredentialPaths(req.Env))
	if e != nil {
		return harness.Result{}, e
	}
	// Snapshot complete source JSONL records only. The working agent may append
	// concurrently; never copy a half-written record or modify its transcript.
	f, e := os.Open(source)
	if e != nil {
		return harness.Result{}, e
	}
	b, e := io.ReadAll(io.LimitReader(f, 64<<20+1))
	f.Close()
	if e != nil || len(b) > 64<<20 {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	end := bytes.LastIndexByte(b, '\n')
	if end < 0 {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	rel, e := filepath.Rel(cfg.home, source)
	if e != nil || strings.HasPrefix(rel, "..") || !strings.HasPrefix(rel, "sessions"+string(filepath.Separator)) {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	dest := filepath.Join(home, rel)
	if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return harness.Result{}, e
	}
	if e = os.WriteFile(dest, b[:end+1], 0600); e != nil {
		return harness.Result{}, e
	}
	if auth, err := os.ReadFile(filepath.Join(cfg.home, "auth.json")); err == nil {
		// A private copy must not rotate the source session's OAuth refresh token.
		// Expired credentials fail closed; the normal runner owns authentication.
		var document map[string]any
		if json.Unmarshal(auth, &document) != nil {
			return harness.Result{}, harness.ErrForkUnsupported
		}
		if tokens, ok := document["tokens"].(map[string]any); ok {
			tokens["refresh_token"] = ""
		}
		auth, e = json.Marshal(document)
		if e != nil {
			return harness.Result{}, e
		}
		if e = os.WriteFile(filepath.Join(home, "auth.json"), auth, 0600); e != nil {
			return harness.Result{}, e
		}
	}
	// Preserve only model/provider routing. Everything that can execute or send
	// session contents elsewhere is absent from the fresh home.
	user := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(cfg.home, "config.toml")); err == nil {
		if _, e = toml.Decode(string(raw), &user); e != nil {
			return harness.Result{}, harness.ErrForkUnsupported
		}
	}
	safe, e := asideModelConfig(user, req.Provider)
	if e != nil {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	// Read-only sandboxes permit reads. Remove model-selected file tools too:
	// apply_patch can disclose file contents in errors even without a shell.
	catalog, models, e := asideModelCatalog(filepath.Join(cfg.home, "models_cache.json"))
	if e != nil {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	catalogPath := filepath.Join(home, "models.json")
	if e = os.WriteFile(catalogPath, catalog, 0600); e != nil {
		return harness.Result{}, e
	}
	safe["model_catalog_json"] = catalogPath
	var config bytes.Buffer
	if e = toml.NewEncoder(&config).Encode(safe); e != nil {
		return harness.Result{}, e
	}
	if e = os.WriteFile(filepath.Join(home, "config.toml"), config.Bytes(), 0600); e != nil {
		return harness.Result{}, e
	}
	// Run outside the source cwd: no project config, AGENTS, hooks or plugins.
	cwd := filepath.Join(home, "work")
	if e = os.Mkdir(cwd, 0700); e != nil {
		return harness.Result{}, e
	}
	if req.Model == "" {
		req.Model = c.opts.Model
	}
	req.Workdir = cwd
	req.ExtraDirs = nil
	req.Access = harness.AccessReadonly
	req.Fork = true
	req.EphemeralFork = true
	req.MCP = nil
	req.MCPTools = false
	env := harness.AsideEnvironment(append(os.Environ(), req.Env...))
	var clean []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "CODEX_") && k != "CODEX_API_KEY" || strings.HasPrefix(k, "OTEL_") || strings.Contains(k, "DEBUG") || k == "RUST_LOG" {
			continue
		}
		clean = append(clean, kv)
	}
	tmp := filepath.Join(home, "tmp")
	if e = os.MkdirAll(tmp, 0700); e != nil {
		return harness.Result{}, e
	}
	req.Env = append(clean, "CODEX_HOME="+home, "RUST_LOG=off", "TMPDIR="+tmp)
	p := &harness.ProviderSettings{}
	if req.Provider != nil {
		p.Env = map[string]string{}
		for k, v := range req.Provider.Env {
			if strings.HasPrefix(k, "CODEX_") && k != "CODEX_API_KEY" || strings.HasPrefix(k, "OTEL_") || strings.Contains(k, "DEBUG") || k == "RUST_LOG" || k == "HOME" || k == "TMPDIR" || k == "TMP" || k == "TEMP" {
				continue
			}
			if !strings.HasPrefix(strings.ToUpper(k), "MYCO_") || k == "MYCO_CODEX_API_KEY" {
				p.Env[k] = v
			}
		}
		p.Model = req.Provider.Model

	}
	for _, feature := range asideDisabledFeatures {
		p.ConfigArgs = append(p.ConfigArgs, "-c", "features."+feature+"=false")
	}
	p.ConfigArgs = append(p.ConfigArgs, "-c", `otel.exporter="none"`, "-c", `otel.trace_exporter="none"`, "-c", "otel.log_user_prompt=false", "-c", `web_search="disabled"`, "-c", `approval_policy="never"`, "-c", `sandbox_mode="read-only"`, "-c", `history.persistence="none"`)
	req.Provider = p
	original := req.OnEvent
	req.OnEvent = func(ev harness.Event) {
		if original != nil && (ev.Kind == "usage" || ev.Kind == "quota") {
			original(ev)
		}
	}
	h, _ := New(harness.Options{Binary: c.opts.Binary, ClientVersion: c.opts.ClientVersion, Access: harness.AccessReadonly})
	isolated := h.(*codex)
	isolated.asideWrapper = wrapper
	isolated.asideModels = models
	defer isolated.Close()
	res, err := isolated.runServerAttempt(ctx, req, false)
	if err != nil || res.SessionID == "" || res.SessionID == req.SessionID {
		return harness.Result{}, errors.New("private read-only fork unavailable")
	}
	return res, nil
}

// Read provider routing through TOML, including inline tables. Filtering just
// the override's key would miss executable helpers nested inside its value.
func asideModelConfig(user map[string]any, p *harness.ProviderSettings) (map[string]any, error) {
	safe := map[string]any{"cli_auth_credentials_store": "file"}
	copyKeys := func(source map[string]any) {
		for _, k := range []string{"model", "model_provider", "model_providers", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity", "model_context_window", "model_max_output_tokens", "model_auto_compact_token_limit", "disable_response_storage", "openai_base_url", "preferred_auth_method"} {
			if v, ok := source[k]; ok {
				if k == "model_providers" {
					dest, _ := safe[k].(map[string]any)
					if dest == nil {
						dest = map[string]any{}
					}
					if providers, ok := v.(map[string]any); ok {
						for name, provider := range providers {
							merged := map[string]any{}
							if old, ok := dest[name].(map[string]any); ok {
								for k, v := range old {
									merged[k] = v
								}
							}
							if fields, ok := provider.(map[string]any); ok {
								for k, v := range fields {
									merged[k] = v
								}
							} else {
								dest[name] = provider
								continue
							}
							dest[name] = merged
						}
					}
					safe[k] = dest
				} else {
					safe[k] = v
				}
			}
		}
	}
	copyKeys(user)
	if p != nil {
		if p.Model != "" {
			safe["model"] = p.Model
		}
		if len(p.ConfigArgs)%2 != 0 {
			return nil, harness.ErrForkUnsupported
		}
		for i := 0; i < len(p.ConfigArgs); i += 2 {
			if p.ConfigArgs[i] != "-c" && p.ConfigArgs[i] != "--config" {
				return nil, harness.ErrForkUnsupported
			}
			override := map[string]any{}
			if _, e := toml.Decode(p.ConfigArgs[i+1], &override); e != nil {
				return nil, e
			}
			copyKeys(override)
		}
	}
	if providers, ok := safe["model_providers"].(map[string]any); ok {
		for name, raw := range providers {
			fields, ok := raw.(map[string]any)
			if !ok {
				return nil, harness.ErrForkUnsupported
			}
			allowed := map[string]any{}
			for _, k := range []string{"name", "base_url", "env_key", "env_key_instructions", "experimental_bearer_token", "wire_api", "query_params", "http_headers", "env_http_headers", "requires_openai_auth", "supports_websockets", "request_max_retries", "stream_max_retries", "stream_idle_timeout_ms"} {
				if v, ok := fields[k]; ok {
					allowed[k] = v
				}
			}
			providers[name] = allowed
		}
	}
	return safe, nil
}

// A private catalog preserves routing/capability metadata but cannot register
// model-dependent filesystem or experimental tools. Unknown models fail closed.
func asideModelCatalog(path string) ([]byte, map[string]bool, error) {
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, nil, e
	}
	var catalog struct {
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal(raw, &catalog) != nil || len(catalog.Models) == 0 {
		return nil, nil, harness.ErrForkUnsupported
	}
	models := map[string]bool{}
	for _, model := range catalog.Models {
		slug, _ := model["slug"].(string)
		if slug == "" {
			return nil, nil, harness.ErrForkUnsupported
		}
		models[slug] = true
		model["apply_patch_tool_type"] = nil
		model["experimental_supported_tools"] = []string{}
		model["supports_search_tool"] = false
	}
	encoded, e := json.Marshal(catalog)
	return encoded, models, e
}
