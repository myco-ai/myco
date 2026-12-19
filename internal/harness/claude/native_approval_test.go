package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

func TestNativeApprovalClaudeProcessContinuesEveryRetry(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(map[bool]string{false: "deny", true: "ask"}[allow], func(t *testing.T) {
			c, req, log := liveFixture(t)
			req.Env = append(req.Env, "TEST_MODE=native")
			req.NativeApprovalPolicy = harness.NativeApprovalDeny
			if allow {
				req.NativeApprovalPolicy = harness.NativeApprovalAsk
			}
			var calls atomic.Int64
			req.OnNativeApproval = func(ctx context.Context, in harness.NativeApproval) bool {
				calls.Add(1)
				if in.RequiredAccess != harness.AccessFull || !strings.Contains(in.Operation, "echo fixture") {
					t.Errorf("request %+v", in)
				}
				return allow
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := c.Run(ctx, req)
			if err != nil || res.Output != "continued after decision" || calls.Load() != 2 {
				t.Fatalf("result=%+v err=%v calls=%d log=%s", res, err, calls.Load(), logText(t, log))
			}
			body := logText(t, log)
			want := `"behavior":"deny"`
			if allow {
				want = `"behavior":"allow"`
			}
			if strings.Count(body, want) != 2 || strings.Contains(body, "updatedPermissions") {
				t.Fatalf("wrong or persistent decision: %s", body)
			}
		})
	}
}
func TestNativeApprovalClaudeNoOneshotAsk(t *testing.T) {
	c, req, log := liveFixture(t)
	req.Env = append(req.Env, "TEST_MODE=unsupported")
	req.NativeApprovalPolicy = harness.NativeApprovalAsk
	_, err := c.Run(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "fallback was not dispatched") {
		t.Fatal(err)
	}
	if strings.Contains(logText(t, log), "oneshot") {
		t.Fatal("one-shot fallback")
	}
}
func TestNativeApprovalWriteAccessResolvesSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if got := nativeWriteAccess(root, filepath.Join(root, "link", "missing.txt")); got != harness.AccessFull {
		t.Fatal(got)
	}
	if got := nativeWriteAccess(root, "inside/new.txt"); got != harness.AccessWorkspace {
		t.Fatal(got)
	}
}

type nativeCapture struct{ data []byte }

func (w *nativeCapture) Write(p []byte) (int, error) {
	w.data = append(w.data, p...)
	return len(p), nil
}
func (w *nativeCapture) Close() error { return nil }
func TestNativeApprovalClaudeCancelledRequestCannotWriteAcceptance(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	finished := make(chan struct{})
	w := &nativeCapture{}
	p := &liveProcess{stdin: w, done: make(chan struct{})}
	req := harness.Request{OnNativeApproval: func(ctx context.Context, _ harness.NativeApproval) bool { close(started); <-ctx.Done(); return true }}
	var control nativeControl
	if err := json.Unmarshal([]byte(`{"type":"control_request","request_id":"id","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"x","input":{"command":"echo fixture"}}}`), &control); err != nil {
		t.Fatal(err)
	}
	go func() { defer close(finished); p.answerNative(ctx, req, control) }()
	<-started
	cancel()
	<-finished
	if len(w.data) != 0 {
		t.Fatalf("late acceptance: %s", w.data)
	}
}
