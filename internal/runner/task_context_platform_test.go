package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/runcontext"
)

func TestEveryPlatformKeepsFreshTaskEnvironment(t *testing.T) {
	r := New(newFakeHub(), preparingHarness{}, NewMemorySessions(), nil, Options{StatePath: filepath.Join(t.TempDir(), "state.json")}, quiet())
	exe, _ := os.Executable()
	for _, id := range []string{"msg_first", "msg_second"} {
		m := api.Message{ID: id, Type: "task"}
		req := harness.Request{Env: append(runcontext.Legacy(runcontext.Data{Message: id, Type: "task"}), "MYCO_BIN="+exe)}
		end, err := r.bindTaskContext(t.Context(), "session", m, &req)
		if err != nil {
			t.Fatal(err)
		}
		if err = end(); err != nil {
			t.Fatal(err)
		}
		if runcontext.EnvValue(req.Env, "MYCO_MESSAGE_ID") != id || runcontext.EnvValue(req.Env, runcontext.PathEnv) != "" {
			t.Fatal("launch opted into shared task context")
		}
	}
}

func TestColdContextOverridesInheritedProviderAndMCPRouting(t *testing.T) {
	r := New(newFakeHub(), preparingHarness{}, NewMemorySessions(), nil, Options{}, quiet())
	inherited := map[string]string{"MYCO_MESSAGE_ID": "msg_stale", "MYCO_RUN_CONTEXT": "/old/context", "MYCO_PROJECT": "old", "KEPT": "value"}
	req := harness.Request{Env: []string{"MYCO_MESSAGE_ID=msg_stale", "MYCO_RUN_CONTEXT=/old/context"}, Provider: &harness.ProviderSettings{Env: inherited}, MCP: []mcp.Server{{Definition: api.MCPDefinition{Transport: "stdio"}, Env: inherited}}}
	m := api.Message{ID: "msg_new", ThreadID: "thread", From: "sender", Type: "task", Project: "project"}
	_, err := r.bindTaskContext(t.Context(), "session", m, &req)
	if err != nil {
		t.Fatal(err)
	}
	if runcontext.EnvValue(req.Env, "MYCO_MESSAGE_ID") != m.ID || runcontext.EnvValue(req.Env, runcontext.PathEnv) != "" {
		t.Fatal("inherited context survived")
	}
	if req.Provider.Env["MYCO_MESSAGE_ID"] != "" || req.Provider.Env["KEPT"] != "value" {
		t.Fatal("provider metadata not isolated")
	}
	if req.MCP[0].Env["MYCO_MESSAGE_ID"] != m.ID || req.MCP[0].Env["MYCO_PROJECT"] != m.Project || req.MCP[0].Env[runcontext.PathEnv] != "" || req.MCP[0].Env["KEPT"] != "value" {
		t.Fatal("MCP metadata not isolated")
	}
	if inherited["MYCO_MESSAGE_ID"] != "msg_stale" {
		t.Fatal("input map was mutated")
	}
}
