package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/myco-ai/myco/internal/harness"
)

func (c *claude) CheckAside(ctx context.Context, req harness.Request) error {
	if len(c.opts.Args) != 0 || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		return harness.ErrForkUnsupported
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
		return harness.ErrForkUnsupported
	}
	st, e := os.Stat(binary)
	if e != nil {
		return harness.ErrForkUnsupported
	}
	key := fmt.Sprintf("%s:%d:%d", binary, st.Size(), st.ModTime().UnixNano())
	if supported, ok := c.asideCaps.Load(key); ok {
		if supported.(bool) {
			return nil
		}
		return harness.ErrForkUnsupported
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
			return harness.ErrForkUnsupported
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
		return harness.ErrForkUnsupported
	}
	c.asideCaps.Store(key, true)
	return nil
}
func (c *claude) RunAside(ctx context.Context, req harness.Request) (harness.Result, error) {
	if e := c.CheckAside(ctx, req); e != nil {
		return harness.Result{}, e
	}
	if req.SessionID == "" || strings.ContainsAny(req.SessionID, "/\\*?[]") {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	workdir, e := filepath.Abs(req.Workdir)
	if e != nil || req.Workdir == "" {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	workdir, e = filepath.EvalSymlinks(workdir)
	if e != nil {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	home, _ := os.UserHomeDir()
	if rel, e := filepath.Rel(workdir, home); e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return harness.Result{}, harness.ErrForkUnsupported
	}
	req.Workdir = workdir
	denied := []string{"Bash", "PowerShell", "Edit", "Write", "NotebookEdit", "Agent", "Task", "WebFetch", "WebSearch", "mcp__*"}
	for _, path := range harness.AsideCredentialPaths(req.Env) {
		if rel, e := filepath.Rel(path, workdir); e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return harness.Result{}, harness.ErrForkUnsupported
		}
		for _, tool := range []string{"Read", "Glob", "Grep"} {
			denied = append(denied, tool+"(/"+filepath.ToSlash(path)+")", tool+"(/"+filepath.ToSlash(path)+"/**)")
		}
	}
	allowed := []string{"Read(./**)", "Glob(./**)", "Grep(./**)"}
	dir, e := os.MkdirTemp("", "myco-aside-")
	if e != nil {
		return harness.Result{}, e
	}
	defer os.RemoveAll(dir)
	settings := map[string]any{"env": asideProviderEnvironment(req), "disableAllHooks": true, "autoMemoryEnabled": false, "permissions": map[string]any{"allow": allowed, "deny": denied, "blockReadsOutsideWorkingDirectories": true}}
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
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--resume", req.SessionID, "--fork-session", "--no-session-persistence", "--restricted", "--safe-mode", "--tools", "Read,Glob,Grep", "--allowedTools", strings.Join(allowed, ","), "--permission-mode", "plan", "--permission-prompts", "none", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--disable-slash-commands", "--settings", path, "--debug-file", os.DevNull}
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
	clean = append(clean, "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	var live liveParser
	cost := &liveProcess{cost: sessionCost(req)}
	proc := harness.Process{Binary: c.opts.Binary, Args: args, Stdin: req.Prompt, Workdir: req.Workdir, Env: clean, CleanEnv: true, MaxOutput: 1 << 20}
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
