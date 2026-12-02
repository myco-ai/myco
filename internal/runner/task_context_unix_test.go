//go:build unix

package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestRunnerPublishesAndInvalidatesEachTaskBeforeReuse(t *testing.T) {
	for _, capable := range []bool{true, false} {
		t.Run(map[bool]string{true: "context-aware-cli", false: "old-cli"}[capable], func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "myco")
			script := "#!/bin/sh\nprintf '%s\\n' '{\"run_context_protocol\":2}'\n"
			if !capable {
				script = "#!/bin/sh\nexit 2\n"
			}
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			a := api.Message{ID: "msg_first", ThreadID: "msg_thread", Type: "task", From: "first"}
			b := api.Message{ID: "msg_second", ThreadID: "msg_thread", Type: "task", From: "second"}
			hub := newFakeHub(a, b)
			if !runcontext.OriginSupported {
				t.Skip("unsupported origin inspection")
			}
			var old *runcontext.Snapshot
			var launchEnv []string
			current := a
			read := func(req harness.Request) {
				get := func(k string) string { return runcontext.EnvValue(req.Env, k) }
				if !capable {
					if get("MYCO_MESSAGE_ID") != current.ID || get(runcontext.PathEnv) != "" {
						t.Error("legacy CLI received indirection or stale ID")
					}
					return
				}
				if get("MYCO_MESSAGE_ID") != runcontext.Sentinel {
					t.Error("real ID leaked into reusable process")
				}
				for _, kv := range req.Env {
					if strings.Contains(kv, "msg_first") || strings.Contains(kv, "msg_second") {
						t.Error("per-message metadata remained in launch environment")
					}
				}
				if err := runcontext.BindProcess(os.Getpid(), req.Env); err != nil {
					t.Error(err)
					return
				}
				s, _, err := runcontext.Resolve(get)
				if err != nil {
					t.Error(err)
					return
				}
				if s.Message != current.ID || s.From != current.From {
					t.Error("Prepare/Run saw stale task")
				}
				if current.ID == a.ID {
					old = s
					launchEnv = append([]string{}, req.Env...)
				} else {
					if old.Check() == nil {
						t.Error("old CLI invocation stayed authorized")
					}
					if !reflect.DeepEqual(launchEnv, req.Env) {
						t.Error("safe second task changed the harness environment")
					}
				}
			}
			h := contextHarness{prepare: read, run: func(req harness.Request) (harness.Result, error) {
				read(req)
				return harness.Result{Output: "done", SessionID: "native-session"}, nil
			}}
			r := New(hub, h, NewMemorySessions(), nil, Options{Self: "fixture", StatePath: filepath.Join(dir, "state.json"), Env: []string{"MYCO_BIN=" + bin, "PATH=" + os.Getenv("PATH")}}, quiet())
			r.Handle(t.Context(), a)
			if old != nil && old.Check() == nil {
				t.Fatal("context stayed active between tasks")
			}
			current = b
			r.Handle(t.Context(), b)
			if capable && (old == nil || old.Check() == nil) {
				t.Fatal("missing lifecycle invalidation")
			}
		})
	}
}
