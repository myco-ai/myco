package codex

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

func TestNativeApprovalCodexProcessContinues(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(map[bool]string{false: "deny", true: "ask"}[allow], func(t *testing.T) {
			c, req, path := fakeCodex(t, "native-approval")
			req.NativeApprovalPolicy = harness.NativeApprovalDeny
			if allow {
				req.NativeApprovalPolicy = harness.NativeApprovalAsk
			}
			var calls atomic.Int64
			req.OnNativeApproval = func(ctx context.Context, in harness.NativeApproval) bool {
				calls.Add(1)
				if in.RequiredAccess != harness.AccessFull || in.Operation != "echo fixture" || !strings.Contains(in.Delta, "outside the sandbox") {
					t.Errorf("request: %+v", in)
				}
				return allow
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := c.Run(ctx, req)
			if err != nil || res.Output != "continued after decision" || calls.Load() != 1 {
				t.Fatalf("result=%+v err=%v calls=%d", res, err, calls.Load())
			}
			found := false
			for _, row := range readFakeLog(t, path) {
				if row.Method == "answer" {
					found = true
					var v map[string]any
					if err := json.Unmarshal(row.Params, &v); err != nil {
						t.Fatal(err)
					}
					want := "decline"
					if allow {
						want = "accept"
					}
					if v["decision"] != want || len(v) != 1 {
						t.Fatalf("approval widened: %s", row.Params)
					}
				}
			}
			if !found {
				t.Fatal("missing native response")
			}
		})
	}
}
func TestNativeApprovalCodexNoExecFallback(t *testing.T) {
	c, req, path := fakeCodex(t, "old")
	req.NativeApprovalPolicy = harness.NativeApprovalAsk
	_, err := c.Run(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "fallback was not dispatched") {
		t.Fatal(err)
	}
	for _, row := range readFakeLog(t, path) {
		if row.Method == "exec" {
			t.Fatal("replayed via exec")
		}
	}
}

type nativeCapture struct{ data []byte }

func (w *nativeCapture) Write(p []byte) (int, error) {
	w.data = append(w.data, p...)
	return len(p), nil
}
func (w *nativeCapture) Close() error { return nil }
func TestNativeApprovalCodexRejectsUnboundAndBroadGrants(t *testing.T) {
	for _, tc := range []struct{ name, method, params string }{
		{"old_turn", "item/commandExecution/requestApproval", `{"threadId":"thread","turnId":"old","itemId":"x","command":"echo fixture"}`},
		{"network_group", "item/commandExecution/requestApproval", `{"threadId":"thread","turnId":"turn","itemId":"x","networkApprovalContext":{"host":"example.test","protocol":"https"}}`},
		{"persistent_only", "item/commandExecution/requestApproval", `{"threadId":"thread","turnId":"turn","itemId":"x","command":"echo fixture","availableDecisions":["acceptForSession"]}`},
		{"permissions", "item/permissions/requestApproval", `{"threadId":"thread","turnId":"turn","itemId":"x","permissions":{"fileSystem":{"write":["/"]}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &nativeCapture{}
			s := &appServer{stdin: w, done: make(chan struct{})}
			req := harness.Request{OnNativeApproval: func(_ context.Context, in harness.NativeApproval) bool {
				if in.RequiredAccess != "" {
					t.Errorf("unsafe approval offered: %+v", in)
				}
				return true
			}}
			s.answerNative(context.Background(), req, rpcMessage{ID: json.RawMessage(`"id"`), Method: tc.method, Params: json.RawMessage(tc.params)}, "thread", "turn", "")
			if strings.Contains(string(w.data), `"accept"`) || strings.Contains(string(w.data), `"acceptForSession"`) || strings.Contains(string(w.data), `"write"`) {
				t.Fatalf("broadened permissions: %s", w.data)
			}
		})
	}
}
func TestNativeApprovalCodexCancelledRequestCannotWriteAcceptance(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	finished := make(chan struct{})
	w := &nativeCapture{}
	s := &appServer{stdin: w, done: make(chan struct{})}
	req := harness.Request{OnNativeApproval: func(ctx context.Context, _ harness.NativeApproval) bool { close(started); <-ctx.Done(); return true }}
	go func() {
		defer close(finished)
		s.answerNative(ctx, req, rpcMessage{ID: json.RawMessage(`"id"`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"threadId":"thread","turnId":"turn","itemId":"x","command":"echo fixture"}`)}, "thread", "turn", "")
	}()
	<-started
	cancel()
	<-finished
	if len(w.data) != 0 {
		t.Fatalf("late acceptance: %s", w.data)
	}
}
