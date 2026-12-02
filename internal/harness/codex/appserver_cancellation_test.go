package codex

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// Review: a thread/resume whose response is lost to cancellation leaves the
// thread loaded in Codex but unknown to myco; the next task skips unload and
// its loaded resume keeps the previous task's environment.
func TestReviewCancelledResumeLeaksEnv(t *testing.T) {
	c, req, path := nativeFixture(t, "slow-resume")
	a, err := c.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	b := req
	b.SessionID = a.SessionID
	b.Env = append(append([]string{}, req.Env...), "MYCO_MESSAGE_ID=task-b")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, err = c.Run(ctx, b)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancellation during resume, got %v", err)
	}
	t.Logf("task b err: %v", err)
	time.Sleep(600 * time.Millisecond)
	cc := req
	cc.SessionID = a.SessionID
	cc.Env = append(append([]string{}, req.Env...), "MYCO_MESSAGE_ID=task-c")
	if _, err = c.Run(context.Background(), cc); err != nil {
		t.Fatal(err)
	}
	var envs []string
	procs := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			procs++
		}
		if x.Method == "tool_env" {
			var env map[string]string
			_ = json.Unmarshal(x.Params, &env)
			envs = append(envs, env["MYCO_MESSAGE_ID"])
		}
	}
	t.Logf("processes=%d tool envs=%v", procs, envs)
	if envs[len(envs)-1] != "task-c" {
		t.Fatalf("task C's tools saw MYCO_MESSAGE_ID=%q", envs[len(envs)-1])
	}
}
