//go:build unix

package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/runcontext"
)

type contextHarness struct {
	prepare func(harness.Request)
	run     func(harness.Request) (harness.Result, error)
}

func (contextHarness) Name() string                                         { return "context-fixture" }
func (h contextHarness) Prepare(_ context.Context, r harness.Request) error { h.prepare(r); return nil }
func (h contextHarness) Run(_ context.Context, r harness.Request) (harness.Result, error) {
	return h.run(r)
}

func TestRunnerKeepsFreshTaskEnvironmentBeforePrepare(t *testing.T) {
	for _, capable := range []bool{true, false} {
		t.Run(map[bool]string{true: "context-aware-cli", false: "old-cli"}[capable], func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "myco")
			script := "#!/bin/sh\n: > \"" + filepath.Join(dir, "probe") + "\"\nprintf '%s\\n' '{\"run_context_protocol\":2}'\n"
			if !capable {
				script = "#!/bin/sh\nexit 2\n"
			}
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			a := api.Message{ID: "msg_first", ThreadID: "msg_thread", Type: "task", From: "first"}
			b := api.Message{ID: "msg_second", ThreadID: "msg_thread", Type: "task", From: "second"}
			hub := newFakeHub(a, b)
			current := a
			read := func(req harness.Request) {
				get := func(k string) string { return runcontext.EnvValue(req.Env, k) }
				if get("MYCO_MESSAGE_ID") != current.ID || get("MYCO_FROM") != current.From || get(runcontext.PathEnv) != "" || get(runcontext.BindingEnv) != "" {
					t.Error("CLI received indirection or stale ID")
				}
			}
			h := contextHarness{prepare: read, run: func(req harness.Request) (harness.Result, error) {
				read(req)
				return harness.Result{Output: "done", SessionID: "native-session"}, nil
			}}
			r := New(hub, h, NewMemorySessions(), nil, Options{Self: "fixture", StatePath: filepath.Join(dir, "state.json"), Env: []string{"MYCO_BIN=" + bin, "PATH=" + os.Getenv("PATH")}}, quiet())
			r.Handle(t.Context(), a)
			current = b
			r.Handle(t.Context(), b)
			if _, err := os.Stat(filepath.Join(dir, "probe")); !os.IsNotExist(err) {
				t.Fatal("cold launch unexpectedly probed CLI", err)
			}
		})
	}
}
