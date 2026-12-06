package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type asideFakeHub struct {
	*fakeHub
	result    api.AsideResult
	activeErr error
	reports   []api.UsageReport
}

func (h *asideFakeHub) Health(context.Context) (*api.Health, error) {
	return &api.Health{Aside: true}, nil
}
func (h *asideFakeHub) PullAsides(context.Context, string, time.Duration) ([]api.Aside, error) {
	return nil, nil
}
func (h *asideFakeHub) AsideActive(context.Context, string, string, string) error { return h.activeErr }
func (h *asideFakeHub) AnswerAside(_ context.Context, _ string, r api.AsideResult) error {
	h.result = r
	return nil
}

func (h *asideFakeHub) PostUsage(_ context.Context, in api.UsageRequest) (*api.UsageRecorded, error) {
	h.reports = append(h.reports, in.Reports...)
	return &api.UsageRecorded{}, nil
}

type asideFakeHarness struct {
	fakeHarness
	fnAside func(context.Context, harness.Request) (harness.Result, error)
}

func (h asideFakeHarness) CheckAside(context.Context, harness.Request) error { return nil }
func (h asideFakeHarness) RunAside(ctx context.Context, r harness.Request) (harness.Result, error) {
	return h.fnAside(ctx, r)
}
func TestAsideForkIsIndependentReadonlyAndNotDelivered(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	hub := &asideFakeHub{fakeHub: newFakeHub()}
	sessions := NewMemorySessions()
	_ = sessions.Put("agent", "source")
	called := false
	h := asideFakeHarness{fnAside: func(ctx context.Context, req harness.Request) (harness.Result, error) {
		called = true
		if !req.Fork || req.Access != harness.AccessReadonly || req.SessionID != "source" || len(req.MCP) != 0 || strings.Contains(strings.Join(req.Env, "\n"), "MYCO_") {
			t.Fatalf("unsafe request %+v", req)
		}
		req.OnEvent(harness.Event{Kind: "text", Text: "must never become trace"})
		req.OnEvent(harness.Event{Kind: "usage", InputTokens: 30, OutputTokens: 5})
		return harness.Result{SessionID: "discarded", Output: "answer"}, nil
	}}
	r := New(hub, h, sessions, nil, Options{Self: "worker", Env: []string{"MYCO_TOKEN=private", "MYCO_MESSAGE_ID=task", "PATH=/bin"}, CommandRunnerID: "runner"}, quiet())
	unlock := r.lockThread(context.Background(), "agent")
	defer unlock() // a running task holds this lock
	done := make(chan struct{})
	go func() {
		r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Claim: "claim", Question: "q", Deadline: time.Now().Add(time.Second)})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("aside queued behind task")
	}
	if len(hub.reports) != 1 || hub.reports[0].Calls != 1 || hub.reports[0].MessageID != "" || hub.reports[0].InputTokens != 30 {
		t.Fatal("private turn usage not counted separately")
	}
	if !called || hub.result.Answer != "answer" || sessions.Get("agent") != "source" || len(hub.replies) != 0 || len(hub.fails) != 0 {
		t.Fatalf("result %+v", hub.result)
	}
}
func TestAsideNoSessionTimeoutAndNoOrdinaryRunFallback(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	for _, sid := range []string{"", "source"} {
		hub := &asideFakeHub{fakeHub: newFakeHub()}
		sessions := NewMemorySessions()
		_ = sessions.Put("agent", sid)
		called := false
		h := asideFakeHarness{fakeHarness: fakeHarness{fn: func(harness.Request) (harness.Result, error) {
			t.Fatal("ordinary run fallback")
			return harness.Result{}, nil
		}}, fnAside: func(ctx context.Context, r harness.Request) (harness.Result, error) {
			called = true
			<-ctx.Done()
			return harness.Result{}, ctx.Err()
		}}
		r := New(hub, h, sessions, nil, Options{CommandRunnerID: "runner"}, quiet())
		r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Question: "q", Deadline: time.Now().Add(20 * time.Millisecond)})
		want := "no_session"
		if sid != "" {
			want = "timeout"
		}
		if hub.result.Error != want || called != (sid != "") {
			t.Fatalf("%s: %+v called=%v", sid, hub.result, called)
		}
	}
}
func TestAsideUnsupportedHubDoesNotAdvertise(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	calls := 0
	r := New(newFakeHub(), asideFakeHarness{}, NewMemorySessions(), nil, Options{OnAsideSupport: func(bool) { calls++ }}, quiet())
	r.runAsides(context.Background())
	if calls != 0 {
		t.Fatal("unsupported Hub advertised capability")
	}
}
func TestAsideHangupCancelsFork(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	hub := &asideFakeHub{fakeHub: newFakeHub(), activeErr: errors.New("gone")}
	sessions := NewMemorySessions()
	_ = sessions.Put("agent", "source")
	h := asideFakeHarness{fnAside: func(ctx context.Context, _ harness.Request) (harness.Result, error) {
		<-ctx.Done()
		return harness.Result{}, ctx.Err()
	}}
	r := New(hub, h, sessions, nil, Options{CommandRunnerID: "runner"}, quiet())
	start := time.Now()
	r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Deadline: time.Now().Add(10 * time.Second)})
	if time.Since(start) > 3*time.Second {
		t.Fatal("hangup did not cancel")
	}
}

type startupAsideHarness struct {
	asideFakeHarness
	checked *bool
}

func (h startupAsideHarness) CheckAside(context.Context, harness.Request) error {
	*h.checked = true
	return nil
}

type startupAsideHub struct {
	*asideFakeHub
	cancel context.CancelFunc
}

func (h startupAsideHub) PullAsides(context.Context, string, time.Duration) ([]api.Aside, error) {
	h.cancel()
	return nil, context.Canceled
}
func TestAsideStartupNeverRunsCLIProbe(t *testing.T) {
	checked := false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := startupAsideHub{asideFakeHub: &asideFakeHub{fakeHub: newFakeHub()}, cancel: cancel}
	providerRead := false
	h := startupAsideHarness{checked: &checked}
	r := New(hub, h, NewMemorySessions(), nil, Options{CommandRunnerID: "runner", Provider: func() *harness.ProviderSettings {
		providerRead = true
		return &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "never-probe"}}
	}}, quiet())
	r.runAsides(ctx)
	if checked || providerRead {
		t.Fatal("startup executed capability probe or provider lookup")
	}
}

func TestAsideSlotsBelongToEachRunner(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	h := asideFakeHarness{fnAside: func(ctx context.Context, _ harness.Request) (harness.Result, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return harness.Result{SessionID: "copy", Output: "answer"}, nil
		case <-ctx.Done():
			return harness.Result{}, ctx.Err()
		}
	}}
	done := make(chan struct{}, 2)
	for _, name := range []string{"a", "b"} {
		hub := &asideFakeHub{fakeHub: newFakeHub()}
		sessions := NewMemorySessions()
		_ = sessions.Put("agent", "source")
		r := New(hub, h, sessions, nil, Options{Self: name, CommandRunnerID: "runner"}, quiet())
		go func() {
			r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Deadline: time.Now().Add(5 * time.Second)})
			done <- struct{}{}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("another runner consumed this agent's aside slot")
		}
	}
	close(release)
	<-done
	<-done
}
func TestAsidePausedRunnerReturnsImmediately(t *testing.T) {
	activity := &Activity{}
	if !activity.PauseIfIdle() {
		t.Fatal("pause failed")
	}
	hub := &asideFakeHub{fakeHub: newFakeHub()}
	sessions := NewMemorySessions()
	_ = sessions.Put("agent", "source")
	h := asideFakeHarness{fnAside: func(context.Context, harness.Request) (harness.Result, error) {
		t.Fatal("paused runner forked")
		return harness.Result{}, nil
	}}
	r := New(hub, h, sessions, nil, Options{Activity: activity}, quiet())
	start := time.Now()
	r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Deadline: time.Now().Add(time.Minute)})
	if time.Since(start) > time.Second || hub.result.Error != "unavailable" {
		t.Fatal("paused aside waited for Resume")
	}
}

func TestAsideRequestFailureDoesNotDisableInstalledCapability(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	for _, permanent := range []bool{false, true} {
		t.Run(fmt.Sprint(permanent), func(t *testing.T) {
			hub := &asideFakeHub{fakeHub: newFakeHub()}
			sessions := NewMemorySessions()
			_ = sessions.Put("agent", "source")
			attempts := 0
			h := asideFakeHarness{fnAside: func(context.Context, harness.Request) (harness.Result, error) {
				attempts++
				if !permanent && attempts > 1 {
					return harness.Result{SessionID: "new-fork", Output: "current answer"}, nil
				}
				if permanent {
					return harness.Result{}, harness.ErrAsideUnsupported
				}
				return harness.Result{}, harness.ErrForkUnsupported
			}}
			r := New(hub, h, sessions, nil, Options{Self: "worker", CommandRunnerID: "runner"}, quiet())
			r.handleAside(context.Background(), hub, h, api.Aside{ID: "aside", Claim: "claim", Question: "q", Deadline: time.Now().Add(time.Second)})
			if r.asideUnsupported != permanent {
				t.Fatal("request-local failure disabled runner")
			}
			if !permanent {
				r.handleAside(context.Background(), hub, h, api.Aside{ID: "next-aside", Claim: "next", Question: "q2", Deadline: time.Now().Add(time.Second)})
				if hub.result.Answer != "current answer" {
					t.Fatal("next consultation did not recover")
				}
			}
		})
	}
}
