package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

func TestSteerDuringContextBindingRebuildsBeforeDispatch(t *testing.T) {
	for _, preparer := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "preparer"}[preparer], func(t *testing.T) {
			task := api.Message{ID: "msg_task", ThreadID: "thread", From: "sender", Type: "task", Body: "original request"}
			steer := api.Message{ID: "msg_steer", Type: "steer", ReplyTo: task.ID, From: "sender", Body: "include the correction"}
			hub := newFakeHub(task, steer)
			calls, prepares, providers := 0, 0, 0
			run := func(_ context.Context, req harness.Request) (harness.Result, error) {
				calls++
				if !strings.Contains(req.Prompt, task.Body) || !strings.Contains(req.Prompt, steer.Body) {
					t.Error("original request or completed steer lost", req.Prompt)
				}
				return harness.Result{Output: "done", SessionID: "session"}, nil
			}
			var h harness.Harness = fakeHarness{fn: func(req harness.Request) (harness.Result, error) { return run(t.Context(), req) }}
			if preparer {
				h = preparingHarness{prepare: func(context.Context, harness.Request) error { prepares++; return nil }, run: run}
			}
			var r *Runner
			r = New(hub, h, NewMemorySessions(), nil, Options{Self: "fixture", Provider: func() *harness.ProviderSettings {
				providers++
				if providers == 1 {
					if !r.routeSteer(t.Context(), quiet(), steer) {
						t.Error("steer not routed")
					}
				}
				return nil
			}}, quiet())
			r.Handle(t.Context(), task)
			if calls != 1 || providers != 2 || preparer && prepares != 1 {
				t.Fatal("unexpected dispatch count", calls, providers, prepares)
			}
			hub.mu.Lock()
			defer hub.mu.Unlock()
			if hub.status[task.ID] != "done" || hub.status[steer.ID] != "done" || len(hub.fails) != 0 {
				t.Fatal("steer during binding failed task", hub.status, hub.fails)
			}
		})
	}
}
