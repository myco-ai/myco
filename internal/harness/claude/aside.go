package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

func (c *claude) CheckAside(ctx context.Context, req harness.Request) error {
	if len(c.opts.Args) != 0 || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		return harness.ErrAsideUnsupported
	}
	// Managed settings can override an explicit settings file. Do not promise
	// isolated tools/hooks where machine policy may add its own integrations.
	for _, p := range []string{"/Library/Application Support/ClaudeCode/managed-settings.json", "/etc/claude-code/managed-settings.json", filepath.Join(os.Getenv("ProgramFiles"), "ClaudeCode", "managed-settings.json")} {
		if st, e := os.Stat(p); e == nil && st.Size() > 2 {
			return harness.ErrForkUnsupported
		}
	}
	for _, pattern := range []string{"/Library/Application Support/ClaudeCode/managed-settings.d/*.json", "/etc/claude-code/managed-settings.d/*.json", filepath.Join(configDir(req.Env), "remote-settings.json")} {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			if st, e := os.Stat(path); e == nil && st.Size() > 2 {
				return harness.ErrForkUnsupported
			}
		}
	}
	var defaults struct {
		Model        string `json:"model"`
		Effort       string `json:"effortLevel"`
		APIKeyHelper string `json:"apiKeyHelper"`
	}
	if b, e := os.ReadFile(filepath.Join(configDir(req.Env), "settings.json")); e == nil {
		_ = json.Unmarshal(b, &defaults)
	}
	if req.Provider == nil && defaults.APIKeyHelper != "" {
		return harness.ErrForkUnsupported
	}
	for _, k := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		if v := asideProviderEnvironment(req)[k]; v != "" && v != "0" && v != "false" {
			return harness.ErrForkUnsupported
		}
	}
	binary, e := exec.LookPath(c.opts.Binary)
	if e != nil {
		return harness.ErrAsideUnsupported
	}
	st, e := os.Stat(binary)
	if e != nil {
		return harness.ErrAsideUnsupported
	}
	key := fmt.Sprintf("%s:%d:%d", binary, st.Size(), st.ModTime().UnixNano())
	if supported, ok := c.asideCaps.Load(key); ok {
		if supported.(bool) {
			return nil
		}
		return harness.ErrAsideUnsupported
	}
	probeHome, e := os.MkdirTemp("", "myco-aside-capability-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(probeHome)
	out, e := harness.Exec(ctx, harness.Process{Binary: c.opts.Binary, Args: []string{"--help"}, Workdir: probeHome, Env: harness.AsideProbeEnvironment(probeHome), CleanEnv: true, MaxOutput: 256 << 10})

	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return harness.ErrForkUnsupported
	}
	for _, flag := range []string{"--restricted", "--safe-mode", "--no-session-persistence", "--fork-session", "--strict-mcp-config", "--permission-prompts", "--setting-sources"} {
		if !strings.Contains(out.Stdout, flag) {
			c.asideCaps.Store(key, false)
			return harness.ErrAsideUnsupported
		}
	}
	version, e := harness.Exec(ctx, harness.Process{Binary: binary, Args: []string{"--version"}, Workdir: probeHome, Env: harness.AsideProbeEnvironment(probeHome), CleanEnv: true, MaxOutput: 4096})
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return harness.ErrForkUnsupported
	}
	if !asidePathPolicySupported(version.Stdout) {
		c.asideCaps.Store(key, false)
		return harness.ErrAsideUnsupported
	}
	c.asideCaps.Store(key, true)
	return nil
}
func (c *claude) RunAside(ctx context.Context, req harness.Request) (harness.Result, error) {
	req.NativeApprovalPolicy = ""
	req.OnNativeApproval = nil
	if e := c.CheckAside(ctx, req); e != nil {
		return harness.Result{}, e
	}
	if req.SessionID == "" || strings.ContainsAny(req.SessionID, "/\\*?[]") {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	sourceHome := configDir(req.Env)
	sources, _ := filepath.Glob(filepath.Join(sourceHome, "projects", "*", req.SessionID+".jsonl"))
	if len(sources) != 1 {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	dir, e := os.MkdirTemp("", "myco-aside-")
	if e != nil {
		return harness.Result{}, e
	}
	defer os.RemoveAll(dir)
	dir, e = filepath.EvalSymlinks(dir)
	if e != nil {
		return harness.Result{}, e
	}
	privateHome := filepath.Join(dir, "home")
	privateConfig := filepath.Join(dir, "config")
	privateTmp := filepath.Join(dir, "tmp")
	workdir := filepath.Join(dir, "work")
	for _, p := range []string{privateHome, privateConfig, privateTmp, workdir} {
		if e = os.MkdirAll(p, 0700); e != nil {
			return harness.Result{}, e
		}
	}
	// Memory-only consultation: no Read/Glob/Grep or shell tools. In particular,
	// project hard links cannot turn an allowed file path into a credential read.
	// The cwd is also fresh, so project startup files are never imported.
	project := strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(workdir)
	dest := filepath.Join(privateConfig, "projects", project, req.SessionID+".jsonl")
	if e = copyAsideTranscript(sources[0], dest); e != nil {
		return harness.Result{}, e
	}
	guard := c.asideGuard
	if guard == nil {
		guard = harness.AsideGuard
	}
	wrapper, e := guard(ctx, dir, harness.AsideCredentialPaths(req.Env))
	if e != nil {
		return harness.Result{}, e
	}
	providerEnv := asideProviderEnvironment(req)
	if providerEnv["CLAUDE_CODE_OAUTH_TOKEN"] == "" && providerEnv["ANTHROPIC_API_KEY"] == "" && providerEnv["ANTHROPIC_AUTH_TOKEN"] == "" && req.Provider == nil {
		if token := asideOAuthToken(ctx, sourceHome); token != "" {
			providerEnv["CLAUDE_CODE_OAUTH_TOKEN"] = token
		}
	}
	denied := []string{"Read", "Glob", "Grep", "Bash", "PowerShell", "Edit", "Write", "NotebookEdit", "Agent", "Task", "WebFetch", "WebSearch", "mcp__*"}
	settings := map[string]any{"env": providerEnv, "disableAllHooks": true, "autoMemoryEnabled": false, "permissions": map[string]any{"deny": denied, "blockReadsOutsideWorkingDirectories": true}}
	for k := range settings["env"].(map[string]string) {
		if !providerKey(k) {
			delete(settings["env"].(map[string]string), k)
		}
	}
	b, e := json.Marshal(settings)
	if e != nil {
		return harness.Result{}, e
	}
	path := filepath.Join(dir, "settings.json")
	if e = os.WriteFile(path, b, 0600); e != nil {
		return harness.Result{}, e
	}
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--resume", req.SessionID, "--fork-session", "--no-session-persistence", "--restricted", "--safe-mode", "--tools", "", "--permission-mode", "plan", "--permission-prompts", "none", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--disable-slash-commands", "--settings", path, "--debug-file", os.DevNull}
	var defaults struct {
		Model  string `json:"model"`
		Effort string `json:"effortLevel"`
	}
	if b, e := os.ReadFile(filepath.Join(configDir(req.Env), "settings.json")); e == nil {
		_ = json.Unmarshal(b, &defaults)
	}
	providerModel := ""
	if req.Provider != nil {
		providerModel = req.Provider.Model
	}
	if m := firstOf(req.Model, c.opts.Model, providerModel, defaults.Model); m != "" {
		args = append(args, "--model", m)
	}
	if effort := firstOf(req.Effort, defaults.Effort); effort != "" {
		args = append(args, "--effort", effort)
	}
	env := harness.AsideEnvironment(append(os.Environ(), req.Env...))
	// No inherited task credentials, parent-session identity, debug/telemetry
	// exporters or debugging that could persist a private answer.
	var clean []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if (strings.HasPrefix(k, "CLAUDE") && !keepEnv[k]) || strings.HasPrefix(k, "OTEL_") || strings.Contains(k, "DEBUG") {
			continue
		}
		clean = append(clean, kv)
	}
	clean = append(clean, "HOME="+privateHome, "CLAUDE_CONFIG_DIR="+privateConfig, "TMPDIR="+privateTmp, "TMP="+privateTmp, "TEMP="+privateTmp, "XDG_CACHE_HOME="+filepath.Join(privateHome, ".cache"), "XDG_CONFIG_HOME="+filepath.Join(privateHome, ".config"), "XDG_STATE_HOME="+filepath.Join(privateHome, ".state"), "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	var live liveParser
	cost := &liveProcess{cost: sessionCost(req)}
	binary := c.opts.Binary
	if len(wrapper) > 0 {
		args = append(append(append([]string{}, wrapper[1:]...), binary), args...)
		binary = wrapper[0]
	}
	proc := harness.Process{Binary: binary, Args: args, Stdin: req.Prompt, Workdir: workdir, Env: clean, CleanEnv: true, MaxOutput: 1 << 20}
	proc.OnStdoutLine = func(line []byte) {
		var meta struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &meta) == nil && meta.Type == "result" {
			line = cost.accountResult(line)
		}
		for _, ev := range live.events(line) {
			if req.OnEvent != nil && (ev.Kind == "usage" || ev.Kind == "quota") {
				req.OnEvent(ev)
			}
		}
	}
	out, err := harness.Exec(ctx, proc)
	// Do not call finish: it writes raw events to MYCO_TRACE_DIR.
	res, final, ok := parseStream(out.Stdout)
	if err != nil || out.Truncated || !ok || final.IsError || res.SessionID == "" || res.SessionID == req.SessionID {
		return harness.Result{}, errors.New("private read-only fork unavailable")
	}
	return res, nil
}

// Restricted mode ignores user settings. Preserve the selected provider's
// authentication without importing hooks, helper commands or tool settings.
func asideProviderEnvironment(req harness.Request) map[string]string {
	inherited := append(os.Environ(), req.Env...)
	if req.Provider != nil {
		return providerEnvironment(req.Provider, configDir(req.Env), inherited...)
	}
	env := map[string]string{}
	for _, kv := range inherited {
		k, v, ok := strings.Cut(kv, "=")
		if ok && providerKey(k) {
			env[k] = v
		}
	}
	var user struct {
		Env map[string]string `json:"env"`
	}
	if b, e := os.ReadFile(filepath.Join(configDir(req.Env), "settings.json")); e == nil && json.Unmarshal(b, &user) == nil {
		for k, v := range user.Env {
			if providerKey(k) {
				env[k] = v
			}
		}
	}
	return env
}

// This fail-closed file-tool boundary was introduced in 2.1.257. Scoped allow
// rules only grant approval; they are not a replacement for the read boundary.
func asidePathPolicySupported(version string) bool {
	fields := strings.Fields(version)
	if len(fields) == 0 || strings.Trim(fields[0], "0123456789.") != "" {
		return false
	}
	var major, minor, patch int
	if n, _ := fmt.Sscanf(fields[0], "%d.%d.%d", &major, &minor, &patch); n != 3 {
		return false
	}
	return major > 2 || major == 2 && (minor > 1 || minor == 1 && patch >= 257)
}

func copyAsideTranscript(source, dest string) error {
	f, e := os.Open(source)
	if e != nil {
		return e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 64<<20+1))
	if e != nil {
		return e
	}
	if len(raw) > 64<<20 {
		return harness.ErrForkUnsupported
	}
	end := bytes.LastIndexByte(raw, '\n')
	if end < 0 {
		return harness.ErrForkUnsupported
	}
	if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return e
	}
	return os.WriteFile(dest, raw[:end+1], 0600)
}

// Only an unexpired access token crosses into the disposable profile. Refresh
// tokens and the source credential store stay outside the guarded process.
func asideOAuthToken(ctx context.Context, home string) string {
	raw, _ := os.ReadFile(filepath.Join(home, ".credentials.json"))
	if len(raw) == 0 && runtime.GOOS == "darwin" {
		user, _ := os.UserHomeDir()
		defaultHome := filepath.Join(user, ".claude")
		real, _ := filepath.EvalSymlinks(home)
		def, _ := filepath.EvalSymlinks(defaultHome)
		if real != "" && real == def {
			read, end := context.WithTimeout(ctx, 2*time.Second)
			out, e := harness.Exec(read, harness.Process{Binary: "/usr/bin/security", Args: []string{"find-generic-password", "-s", "Claude Code-credentials", "-w"}, MaxOutput: 64 << 10})
			end()
			if e == nil && !out.Truncated {
				raw = []byte(out.Stdout)
			}
		}
	}
	var auth struct {
		OAuth struct {
			Access  string `json:"accessToken"`
			Expires int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &auth) != nil || auth.OAuth.Expires <= time.Now().Add(time.Minute).UnixMilli() {
		return ""
	}
	return auth.OAuth.Access
}
