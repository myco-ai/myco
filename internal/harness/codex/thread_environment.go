package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
)

// Only routing variables move to the thread. Authentication, provider settings,
// MCP secrets, and processwatch ownership remain process isolation boundaries.
var taskEnvironmentKeys = []string{
	"MYCO_MESSAGE_ID", "MYCO_THREAD_ID", "MYCO_FROM", "MYCO_MESSAGE_TYPE", "MYCO_PROJECT",
	"MYCO_RUN_CONTEXT", "MYCO_RUN_CONTEXT_BINDING",
}

func currentTaskEnvironment(req harness.Request) map[string]string {
	values := map[string]string{}
	env := append(os.Environ(), req.Env...)
	if req.Provider != nil {
		env = append(env, req.Provider.EnvList()...)
	}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			values[k] = v
		}
	}
	task := map[string]string{}
	for _, k := range taskEnvironmentKeys {
		task[k] = values[k]
	}
	task["MYCO_RUN_CONTEXT"], task["MYCO_RUN_CONTEXT_BINDING"] = "", ""
	return task
}

func withoutTaskMCP(servers []mcp.Server) []mcp.Server {
	out := append([]mcp.Server{}, servers...)
	for i := range out {
		out[i].Env = make(map[string]string, len(servers[i].Env))
		for k, v := range servers[i].Env {
			out[i].Env[k] = v
		}
		for _, k := range taskEnvironmentKeys {
			delete(out[i].Env, k)
		}
	}
	return out
}

// Unknown platforms, access policies and CLI versions retain immutable process
// environments. Accepting a config field alone does not prove its semantics.
var nativeEnvVersion = regexp.MustCompile(`^codex-cli 0\.(166|167|173)\.0(?:\s|$)`)

func (c *codex) nativeEnvironmentSupported(ctx context.Context, binary string, access harness.Access) bool {
	// A relative launcher can resolve differently after changing to the run's
	// workdir. Qualify only the exact absolute executable that was probed.
	if !filepath.IsAbs(binary) {
		return false
	}
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || (access != harness.AccessFull && access != harness.AccessWorkspace) {
		return false
	}
	st, err := os.Stat(binary)
	if err != nil {
		return false
	}
	key := fmt.Sprintf("%s:%d:%d", binary, st.Size(), st.ModTime().UnixNano())
	if supported, ok := c.nativeVersions.Load(key); ok {
		return supported.(bool)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(probeCtx, binary, "--version").Output()
	if err != nil || probeCtx.Err() != nil {
		return false // cancellation and timeouts are retryable
	}
	supported := err == nil && certifiedNativeVersion(runtime.GOOS, output)
	c.nativeVersions.Store(key, supported)
	return supported
}

func certifiedNativeVersion(platform string, output []byte) bool {
	match := nativeEnvVersion.FindSubmatch(output)
	if len(match) < 2 {
		return false
	}
	switch platform {
	case "darwin":
		return string(match[1]) == "166" || string(match[1]) == "173"
	case "linux":
		return string(match[1]) == "167" || string(match[1]) == "173"
	default:
		return false
	}
}

// A filtered shell may no longer have the profile/credential variables that
// accompany the routing IDs. Preserve the CLI's original policy on a cold run
// rather than injecting IDs after its filters have run.
func restrictedTaskEnvironment(inherit string, exclude, includeOnly []string, filters json.RawMessage, set map[string]string) bool {
	if inherit != "" && inherit != "all" {
		return true
	}
	if len(exclude) > 0 || len(includeOnly) > 0 {
		return true
	}
	raw := bytes.TrimSpace(filters)
	if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) && !bytes.Equal(raw, []byte("[]")) && !bytes.Equal(raw, []byte("{}")) {
		return true
	}
	for key := range set {
		if strings.HasPrefix(strings.ToUpper(key), "MYCO_") {
			return true
		}
	}
	return false
}

func nativeReuseRequested(req harness.Request) bool {
	env := append(os.Environ(), req.Env...)
	if req.Provider != nil {
		env = append(env, req.Provider.EnvList()...)
	}
	value := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == "MYCO_CODEX_NATIVE_REUSE" {
			value = v
		}
	}
	switch strings.ToLower(value) {
	case "0", "false", "off":
		return false
	default:
		return true
	}
}
