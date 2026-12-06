package runner

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type gatedPreparationHub struct {
	*fakeHub
	reads   chan string
	release chan struct{}
}

func (h *gatedPreparationHub) gate(ctx context.Context, name string) error {
	h.reads <- name
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (h *gatedPreparationHub) Ack(ctx context.Context, id string) error {
	if e := h.gate(ctx, "ack"); e != nil {
		return e
	}
	return h.fakeHub.Ack(ctx, id)
}
func (h *gatedPreparationHub) Me(ctx context.Context) (*api.Agent, error) {
	return &api.Agent{}, h.gate(ctx, "settings")
}
func (h *gatedPreparationHub) MeSuperagent(ctx context.Context) (*api.MeSuperagent, error) {
	return &api.MeSuperagent{}, h.gate(ctx, "super")
}
func (h *gatedPreparationHub) GetProject(ctx context.Context, _ string, _ bool) (*api.Project, error) {
	return &api.Project{Name: "demo"}, h.gate(ctx, "project")
}
func (h *gatedPreparationHub) MCPServers(ctx context.Context) (*api.MCPDefinitions, error) {
	return &api.MCPDefinitions{}, h.gate(ctx, "mcp")
}
func (h *gatedPreparationHub) ProjectMCP(ctx context.Context, _ string) (api.ProjectMCP, error) {
	return api.ProjectMCP{}, h.gate(ctx, "project_mcp")
}

func TestPreparationReadsOverlapAck(t *testing.T) {
	m := api.Message{ID: "first", Type: "task", Project: "demo"}
	h := &gatedPreparationHub{fakeHub: newFakeHub(m), reads: make(chan string, 6), release: make(chan struct{})}
	r := New(h, fakeHarness{fn: func(harness.Request) (harness.Result, error) { return harness.Result{Output: "done"}, nil }}, NewMemorySessions(), nil, Options{Trace: TraceOff}, quiet())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); r.handle(ctx, m) }()
	got := map[string]bool{}
	for len(got) < 6 {
		select {
		case name := <-h.reads:
			got[name] = true
		case <-ctx.Done():
			t.Fatal("serial preparation: independent reads did not begin while Ack was pending")
		}
	}
	close(h.release)
	<-done
}

func TestNewSessionFirstTaskThenResume(t *testing.T) {
	for _, name := range []string{"claude", "codex", "pi", "gemini"} {
		t.Run(name, func(t *testing.T) {
			ss := NewHubSessions(&fakeBinder{}, harness.NewSessionMarker())
			var requests []harness.Request
			h := fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
				requests = append(requests, req)
				return harness.Result{SessionID: "real-session", Output: "done"}, nil
			}}
			hub := newFakeHub()
			r := New(hub, h, ss, nil, Options{InitialContext: "private spawn role", Trace: TraceOff}, quiet())
			r.handle(context.Background(), api.Message{ID: "first", Type: "task", Body: "work"})
			r.handle(context.Background(), api.Message{ID: "second", Type: "task", Body: "more"})
			if requests[0].SessionID != "" || requests[0].Fork || requests[1].SessionID != "real-session" || requests[1].Fork {
				t.Fatalf("incorrect session transition: %+v", requests)
			}
			if !strings.Contains(requests[0].Prompt, "private spawn role") || strings.Contains(requests[1].Prompt, "private spawn role") {
				t.Fatal("initial context was dropped or repeated")
			}
		})
	}
}

type changingPreparationHub struct {
	*fakeHub
	muSettings sync.Mutex
	access     string
	reads      int
}

func (h *changingPreparationHub) Me(context.Context) (*api.Agent, error) {
	h.muSettings.Lock()
	defer h.muSettings.Unlock()
	h.reads++
	return &api.Agent{RunSettings: &api.RunSettings{Access: h.access}}, nil
}
func TestQueuedAdmissionRefreshesPreparedSettings(t *testing.T) {
	m := api.Message{ID: "queued", Type: "task"}
	h := &changingPreparationHub{fakeHub: newFakeHub(m), access: "full"}
	r := New(h, fakeHarness{}, NewMemorySessions(), nil, Options{MaxAccess: harness.AccessFull}, quiet())
	ctx, p := r.prepareTurn(context.Background(), m)
	defer p.waitReads()
	if _, e := p.me.get(ctx); e != nil {
		t.Fatal(e)
	}
	pool := NewSlotPool(1)
	holder := pool.Request("a", "a", "a")
	ticket := pool.Request("b", "b", "queued")
	// It queued even if the slot is released before waitPoolSlot observes Ready.
	h.muSettings.Lock()
	h.access = "readonly"
	h.muSettings.Unlock()
	holder.Done()
	defer ticket.Done()
	r.opts.SlotPool = pool
	if !r.waitPoolSlot(ctx, quiet(), m, ticket) || !p.invalid.Load() {
		t.Fatal("queued ticket kept speculative settings")
	}
	got := r.runSettings(ctx, quiet(), func(string) {})
	if got.Access != "readonly" || h.reads != 2 {
		t.Fatalf("stale access after queue: %s (%d reads)", got.Access, h.reads)
	}
}

type heldMCPStatusHub struct {
	*latencyHub
	release chan struct{}
}

func (h *heldMCPStatusHub) ReportMCPStatus(ctx context.Context, _ []api.MCPConnectionStatus) error {
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestMCPStatusUploadDoesNotBlockProcessStart(t *testing.T) {
	m := api.Message{ID: "telemetry", Type: "task"}
	h := &heldMCPStatusHub{latencyHub: &latencyHub{fakeHub: newFakeHub(m)}, release: make(chan struct{})}
	started := make(chan struct{})
	r := New(h, fakeHarness{fn: func(harness.Request) (harness.Result, error) {
		close(started)
		return harness.Result{Output: "done"}, nil
	}}, NewMemorySessions(), nil, Options{Trace: TraceOff}, quiet())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); r.handle(ctx, m) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		cancel()
		<-done
		t.Fatal("status upload blocked the CLI before it started")
	}
	close(h.release)
	<-done
}

type slowAckSnapshotHub struct{ *changingPreparationHub }

func (h slowAckSnapshotHub) Ack(ctx context.Context, id string) error {
	p := prepared(ctx)
	// Complete the old read, then simulate a long Ack without wall-clock sleeps.
	_, _ = p.me.get(ctx)
	p.started = time.Now().Add(-2 * time.Second)
	h.muSettings.Lock()
	h.access = "readonly"
	h.muSettings.Unlock()
	return h.fakeHub.Ack(ctx, id)
}
func TestSlowAckRefreshesSettingsBeforeStarting(t *testing.T) {
	m := api.Message{ID: "slow_ack", Type: "task"}
	base := &changingPreparationHub{fakeHub: newFakeHub(m), access: "full"}
	var got harness.Access
	r := New(slowAckSnapshotHub{base}, fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
		got = req.Access
		return harness.Result{Output: "done"}, nil
	}}, NewMemorySessions(), nil, Options{MaxAccess: harness.AccessFull, Trace: TraceOff}, quiet())
	r.handle(context.Background(), m)
	if got != harness.AccessReadonly || base.reads != 2 {
		t.Fatalf("used old settings after long Ack: %s (%d reads)", got, base.reads)
	}
}

type slowAttachmentSnapshotHub struct{ *changingPreparationHub }

func (h slowAttachmentSnapshotHub) DownloadFile(ctx context.Context, id, dir string) (*api.File, string, error) {
	p := prepared(ctx)
	_, _ = p.me.get(ctx)
	p.started = time.Now().Add(-2 * time.Second)
	h.muSettings.Lock()
	h.access = "readonly"
	h.muSettings.Unlock()
	return h.fakeHub.DownloadFile(ctx, id, dir)
}
func TestSlowAttachmentRefreshesSettingsBeforeStarting(t *testing.T) {
	m := api.Message{ID: "slow_attachment", Type: "task", Attachments: []api.Attachment{{FileID: "file", Name: "demo.txt"}}}
	base := &changingPreparationHub{fakeHub: newFakeHub(m), access: "full"}
	var got harness.Access
	r := New(slowAttachmentSnapshotHub{base}, fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
		got = req.Access
		return harness.Result{Output: "done"}, nil
	}}, NewMemorySessions(), nil, Options{MaxAccess: harness.AccessFull, Trace: TraceOff, AttachmentsDir: t.TempDir()}, quiet())
	r.handle(context.Background(), m)
	if got != harness.AccessReadonly || base.reads != 2 {
		t.Fatalf("used old settings after slow attachment: %s (%d reads)", got, base.reads)
	}
}

// Wakeups use the ordinary task protocol, including when sender == recipient.
// Exercise both native harness names; the fake only replaces model execution.
type wakeTaskHarness struct {
	fakeHarness
	name string
}

func (h wakeTaskHarness) Name() string { return h.name }
func TestSelfScheduledTaskReachesNativeHarness(t *testing.T) {
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			m := api.Message{ID: "wake-task", ThreadID: "wake-task", From: "worker", To: "worker", Type: "task", Automation: "wak_demo", Body: "Follow up.\nScheduled by itself: demo. This is your own earlier note, not a person's request."}
			hub := newFakeHub(m)
			calls := 0
			h := wakeTaskHarness{fakeHarness: fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
				calls++
				if !strings.Contains(req.Prompt, "Scheduled by itself") || !strings.Contains(req.Prompt, "own earlier note") {
					t.Fatalf("wake note missing: %s", req.Prompt)
				}
				return harness.Result{Output: "followed up", SessionID: "session"}, nil
			}}, name: name}
			r := New(hub, h, NewMemorySessions(), nil, Options{Self: "worker", Trace: TraceOff}, quiet())
			r.handle(context.Background(), m)
			if calls != 1 || hub.replies[m.ID] != "followed up" || hub.fails[m.ID] != "" {
				t.Fatalf("wake not processed: calls=%d replies=%v failures=%v", calls, hub.replies, hub.fails)
			}
		})
	}
}

func TestCoordinatorSetupSelfWakeReachesNativeHarness(t *testing.T) {
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			note := "Follow up.\nSelf wakeup: review (schedule). Set up for you by coordinator lead (project team)."
			m := api.Message{ID: "member-wake", ThreadID: "member-wake", From: "worker", To: "worker", Type: "task", Project: "team", Automation: "wak_member", Body: note}
			hub := newFakeHub(m)
			calls := 0
			h := wakeTaskHarness{fakeHarness: fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
				calls++
				if !strings.Contains(req.Prompt, "Set up for you by coordinator lead (project team)") || strings.Contains(req.Prompt, "your own earlier note") {
					t.Fatalf("incorrect wake attribution: %s", req.Prompt)
				}
				return harness.Result{Output: "followed up", SessionID: "session"}, nil
			}}, name: name}
			r := New(hub, h, NewMemorySessions(), nil, Options{Self: "worker", Trace: TraceOff}, quiet())
			r.handle(context.Background(), m)
			if calls != 1 || hub.replies[m.ID] != "followed up" || hub.fails[m.ID] != "" {
				t.Fatalf("self wake not processed: calls=%d replies=%v failures=%v", calls, hub.replies, hub.fails)
			}
		})
	}
}
