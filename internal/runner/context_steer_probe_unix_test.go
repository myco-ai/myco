//go:build darwin || linux

package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

func TestSteerCancelsInFlightContextProbeAndRetries(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "myco")
	ready := filepath.Join(dir, "ready")
	script := `#!/bin/sh
if mkdir "$MYCO_TEST_PROBE_ONCE" 2>/dev/null; then
 : > "$MYCO_TEST_PROBE_READY"
 exec sleep 30
fi
printf '%s\n' '{"run_context_protocol":2}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	task := api.Message{ID: "msg_task", ThreadID: "thread", Type: "task", From: "sender", Body: "original request"}
	steer := api.Message{ID: "msg_steer", Type: "steer", ReplyTo: task.ID, Body: "correction during probe"}
	hub := newFakeHub(task, steer)
	calls := 0
	h := contextHarness{prepare: func(harness.Request) {}, run: func(req harness.Request) (harness.Result, error) {
		calls++
		if !strings.Contains(req.Prompt, task.Body) || !strings.Contains(req.Prompt, steer.Body) {
			t.Error("steer/original lost", req.Prompt)
		}
		return harness.Result{Output: "done", SessionID: "session"}, nil
	}}
	r := New(hub, h, NewMemorySessions(), nil, Options{Self: "fixture", StatePath: filepath.Join(dir, "state.json"), Env: []string{"MYCO_BIN=" + bin, "MYCO_TEST_PROBE_ONCE=" + filepath.Join(dir, "once"), "MYCO_TEST_PROBE_READY=" + ready}}, quiet())
	done := make(chan struct{})
	go func() { defer close(done); r.Handle(t.Context(), task) }()
	deadline := time.After(7 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("probe did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if !r.routeSteer(t.Context(), quiet(), steer) {
		t.Fatal("steer not routed")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled probe/retry did not finish")
	}
	if calls != 1 {
		t.Fatal("prompt dispatched more than once", calls)
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.status[task.ID] != "done" || hub.status[steer.ID] != "done" {
		t.Fatal("task failed or steer lost", hub.status, hub.fails)
	}
}
