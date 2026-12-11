package integration_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

type overviewActivityClock struct{ at atomic.Int64 }

func (c *overviewActivityClock) Now() time.Time          { return time.Unix(0, c.at.Load()).UTC() }
func (c *overviewActivityClock) advance(d time.Duration) { c.at.Add(int64(d)) }

func TestInboxPresenceDoesNotReviveWorkButTaskReadsDo(t *testing.T) {
	c := ctx(t)
	clock := &overviewActivityClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), clock)
	sender := h.client(h.register(api.RegisterRequest{Name: "sender"}))
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude-cloud"}}))
	sent, err := sender.Send(c, api.SendRequest{To: "worker", Body: "a task that may be left unfinished"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.Pull(c, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err = worker.Ack(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	snapshot := func() api.AgentStatus {
		t.Helper()
		ov, err := h.admin().Overview(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range ov.Agents {
			if st.Agent.Name == "worker" {
				return st
			}
		}
		t.Fatal("worker missing")
		return api.AgentStatus{}
	}
	state := func(want string, live, stale int) {
		t.Helper()
		st := snapshot()
		if st.State != want || st.InProgress != live || st.Stale != stale {
			t.Fatalf("state=%s live=%d stale=%d, want %s/%d/%d", st.State, st.InProgress, st.Stale, want, live, stale)
		}
		a, err := h.admin().GetAgent(c, "worker")
		if err != nil || a.State != want || a.InProgress != live {
			t.Fatalf("agent get inconsistent: %+v %v", a, err)
		}
	}
	heartbeat := func() {
		t.Helper()
		if _, err := worker.Me(c); err != nil {
			t.Fatal(err)
		}
	}
	state("working", 1, 0)
	clock.advance(app.StaleSession + time.Minute)
	heartbeat()
	state("idle", 0, 1)
	if _, err = worker.Progress(c, sent.Message.ID, "real work resumed", false); err != nil {
		t.Fatal(err)
	}
	state("working", 1, 0)
	clock.advance(time.Second)
	waitCtx, cancel := context.WithCancel(c)
	done := make(chan error, 1)
	go func() { _, err := worker.WaitPending(waitCtx, time.Minute); done <- err }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("inbox wait did not stop")
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for snapshot().InboxWait != "open" {
		if time.Now().After(deadline) {
			t.Fatal("inbox wait never opened")
		}
		time.Sleep(5 * time.Millisecond)
	}
	state("idle", 0, 1)
	clock.advance(time.Second)
	heartbeat()
	state("idle", 0, 1)
	// Reads are what a running runner does even during a long, silent model
	// turn. They must count immediately, including within the 30s DB throttle.
	if _, err = worker.GetMessage(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	state("working", 1, 0)
	clock.advance(app.StaleSession + time.Minute)
	heartbeat()
	state("idle", 0, 1)
}
