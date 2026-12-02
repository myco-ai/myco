package acp

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
)

func TestPreparedTransportKeepsLoadedSession(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	a := f.h.(*agent)
	var starts atomic.Int32
	req := harness.Request{Workdir: t.TempDir(), Prompt: "hello", OnTiming: func(s string) {
		if s == "process_started" {
			starts.Add(1)
		}
	}}
	if err := a.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.seen(t), "session/new") {
		t.Fatal("Prepare modified the session")
	}
	first, err := f.run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.SessionID = first.SessionID
	second, err := f.run(t.Context(), req)
	if err != nil || second.SessionID != first.SessionID {
		t.Fatalf("%+v %v", second, err)
	}
	log := f.seen(t)
	if starts.Load() != 1 || strings.Count(log, "call initialize") != 1 || strings.Count(log, "call session/new") != 1 || strings.Count(log, "call session/prompt") != 2 || strings.Contains(log, "call session/load") || strings.Contains(log, "call session/resume") {
		t.Fatal(log)
	}
}

func TestFreshResumePrefersNoHistoryReplay(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	_, err := f.run(t.Context(), harness.Request{SessionID: "existing", Workdir: t.TempDir(), Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	log := f.seen(t)
	if !strings.Contains(log, "call session/resume") || strings.Contains(log, "call session/load") {
		t.Fatal(log)
	}
}

func TestLaunchIsolationIncludesContextPermissionsAndMCP(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	a := f.h.(*agent)
	req := harness.Request{SessionID: "existing", Workdir: t.TempDir(), Env: []string{"MYCO_MESSAGE_ID=first"}, Prompt: "hello"}
	key, _ := a.launchKey(t.Context(), req)
	variants := []harness.Request{req, req, req, req, req, req, req}
	variants[0].Env = []string{"MYCO_MESSAGE_ID=second"}
	variants[1].Access = harness.AccessFull
	variants[2].Model = "alternate-model"
	variants[3].Workdir = t.TempDir()
	variants[4].ExtraDirs = []string{t.TempDir()}
	variants[5].MCP = []mcp.Server{{Definition: domain.MCPDefinition{Name: "fixture", Transport: "http", URL: "https://example.invalid"}, Headers: map[string]string{"Authorization": "different-private-token"}}}
	variants[6].Provider = &harness.ProviderSettings{Env: map[string]string{"PRIVATE_KEY": "different-private-key"}}
	for i, v := range variants {
		if k, _ := a.launchKey(t.Context(), v); k == key {
			t.Fatalf("launch setting %d reused", i)
		}
	}
	m := processwatch.New("acp-owner-test")
	defer m.Close()
	owned := processwatch.WithOwner(t.Context(), m, processwatch.Owner{Agent: "other", Session: "other"})
	if k, _ := a.launchKey(owned, req); k == key {
		t.Fatal("owner was ignored")
	}
	var starts atomic.Int32
	req.OnTiming = func(s string) {
		if s == "process_started" {
			starts.Add(1)
		}
	}
	if _, err := f.run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	req.Env = []string{"MYCO_MESSAGE_ID=second"}
	if _, err := f.run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 2 {
		t.Fatal("environment change reused old process")
	}
}

func TestIdleAndCloseReapTransport(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	a := f.h.(*agent)
	req := harness.Request{Workdir: t.TempDir()}
	if err := a.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	var tr *transport
	for _, v := range a.transports {
		tr = v
	}
	tr.idle.Reset(0)
	a.mu.Unlock()
	select {
	case <-tr.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("idle transport did not exit")
	}
	if err := a.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if err := a.Prepare(t.Context(), req); err == nil {
		t.Fatal("closed harness restarted")
	}
}

func TestPromptFailureIsNeverReplayed(t *testing.T) {
	f := newFake(t, "prompt-exit", harness.Options{}, Spec{})
	_, err := f.run(t.Context(), harness.Request{Workdir: t.TempDir(), Prompt: "one delivery"})
	if err == nil {
		t.Fatal("expected disconnected prompt")
	}
	if log := f.seen(t); strings.Count(log, "call session/prompt") != 1 || strings.Count(log, "call initialize") != 1 {
		t.Fatal(log)
	}
}

func TestCancelledPrepareDoesNotPoisonNextRun(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := harness.Request{Workdir: t.TempDir(), Prompt: "hello"}
	_ = f.h.(harness.Preparer).Prepare(ctx, req)
	if _, err := f.run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
}

func TestSessionModelOverrideReachesCLI(t *testing.T) {
	f := newFake(t, "resume", harness.Options{Model: "configured-model"}, Spec{ModelArgs: []string{"--model", "{model}"}})
	_, err := f.run(t.Context(), harness.Request{Workdir: t.TempDir(), Prompt: "hello", Model: "run-model"})
	if err != nil {
		t.Fatal(err)
	}
	if log := f.seen(t); !strings.Contains(log, "--model run-model") {
		t.Fatal(log)
	}
}

func TestExpiredTransportReleasesWriterBeforeReplacement(t *testing.T) {
	f := newFake(t, "resume", harness.Options{}, Spec{})
	a := f.h.(*agent)
	defer a.Close()
	gate := make(chan struct{})
	old := &transport{sessionID: "existing", stopped: make(chan struct{}), cleanup: func() { <-gate }}
	a.retiring = []*transport{old}
	go old.stop(false)
	waiting := make(chan struct{}, 1)
	started := make(chan struct{}, 1)
	req := harness.Request{Workdir: t.TempDir(), SessionID: "existing", OnTiming: func(s string) {
		if s == "acp_waiting_for_previous_process" {
			waiting <- struct{}{}
		}
		if s == "process_started" {
			started <- struct{}{}
		}
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Prepare(ctx, req) }()
	select {
	case <-waiting:
	case <-ctx.Done():
		close(gate)
		t.Fatal("replacement did not wait for retiring writer")
	}
	select {
	case <-started:
		close(gate)
		t.Fatal("replacement started before retirement")
	default:
	}
	close(gate)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("replacement did not start after retirement")
	}
}
