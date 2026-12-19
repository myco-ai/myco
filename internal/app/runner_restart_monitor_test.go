package app_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestRestartMonitorNotifiesOwnerAfterLeaseAndDeduplicatesAcrossHubRestart(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agents, machines, members := sqlite.NewAgentRepo(db), sqlite.NewMachineRepo(db), sqlite.NewMemberRepo(db)
	clock := &fakeClock{t: time.Date(2026, 12, 19, 10, 57, 0, 0, time.UTC)}
	until := clock.t.Add(domain.RestartLease)
	if err := members.Create(ctx, &domain.Member{ID: "owner", Name: "alice", Role: domain.RoleMember, CreatedAt: clock.t}); err != nil {
		t.Fatal(err)
	}
	if err := machines.Create(ctx, &domain.Machine{ID: "computer", Name: "Mac", Owner: "owner", ConfirmedOwner: "owner", NodeID: "node-id", FingerprintHash: strings.Repeat("a", 64), CreatedAt: clock.t, LastSeenAt: clock.t}); err != nil {
		t.Fatal(err)
	}
	node := &domain.Agent{ID: "node-id", Name: "node", Owner: "owner", MachineID: "computer", TokenHash: "node-hash", Binding: domain.Binding{Harness: "machine"}, CreatedAt: clock.t, Runtime: domain.Runtime{RunnerInstance: "old", Away: "updating", RestartingUntil: until}}
	if err := agents.Create(ctx, node); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewNoticeRepo(db)
	sink := &recordingSink{}
	newMonitor := func() (*app.RunnerRestartMonitor, *app.NoticeService) {
		bus := app.NewEventBus()
		notices := app.NewNoticeService(repo, sqlite.NewSettingRepo(db), notify.NewMemory(), security.IDs{}, clock, slog.New(slog.NewTextHandler(io.Discard, nil)))
		monitor := app.NewRunnerRestartMonitor(machines, agents, members, clock, bus)
		notices.AddSource(monitor)
		notices.AddSink(sink)
		notices.Listen(bus)
		return monitor, notices
	}
	monitor, notices := newMonitor()
	defer notices.Close()
	poll := func() {
		t.Helper()
		if err := monitor.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		notices.Drain()
	}
	count := func() int {
		t.Helper()
		f, e := notices.Feed(ctx, "owner", 0, 100, 0)
		if e != nil {
			t.Fatal(e)
		}
		return len(f.Notices)
	}
	poll()
	if count() != 0 {
		t.Fatal("alerted during planned restart lease")
	}
	clock.t = until
	poll()
	poll()
	if count() != 1 {
		t.Fatal("missing or duplicate expiration alert")
	}
	f, _ := notices.Feed(ctx, "owner", 0, 100, 0)
	if !f.Notices[0].Announce || f.Notices[0].Kind != domain.NoticeFailed || !strings.Contains(f.Notices[0].Subject, "Mac") {
		t.Fatalf("owner alert not announced: %+v", f.Notices[0])
	}
	sink.mu.Lock()
	delivered := len(sink.delivered)
	sink.mu.Unlock()
	if delivered != 1 {
		t.Fatalf("owner notification sink deliveries=%d, want 1", delivered)
	}
	notices.Close()
	monitor, notices = newMonitor()
	defer notices.Close()
	poll()
	if count() != 1 {
		t.Fatal("Hub restart duplicated the incident")
	}
	sink.mu.Lock()
	delivered = len(sink.delivered)
	sink.mu.Unlock()
	if delivered != 1 {
		t.Fatalf("Hub restart duplicated owner delivery: %d", delivered)
	}
	// A replacement clears the machine node's lease; a late stale agent
	// report elsewhere on the same computer cannot create a new incident.
	node.Runtime = domain.Runtime{RunnerInstance: "new"}
	if err := agents.SetRuntime(ctx, node.Name, node.Runtime); err != nil {
		t.Fatal(err)
	}
	stale := *node
	stale.ID = "other-id"
	stale.Name = "other"
	stale.TokenHash = "other-hash"
	stale.Binding.Harness = "codex"
	stale.Runtime = domain.Runtime{RunnerInstance: "old", Away: "updating", RestartingUntil: until}
	if err := agents.Create(ctx, &stale); err != nil {
		t.Fatal(err)
	}
	poll()
	if count() != 1 {
		t.Fatal("stale non-machine profile generated a machine alert")
	}
	node.Runtime = domain.Runtime{RunnerInstance: "new", Away: "updating", RestartingUntil: until.Add(time.Minute)}
	agents.SetRuntime(ctx, node.Name, node.Runtime)
	poll()
	if count() != 1 {
		t.Fatal("new unexpired restart generated an alert")
	}
	clock.t = until.Add(time.Minute)
	poll()
	if count() != 2 {
		t.Fatal("a distinct restart incident was suppressed")
	}
}

func TestRestartMonitorRechecksReplacementAndOwnershipBeforeNotice(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agents, machines, members := sqlite.NewAgentRepo(db), sqlite.NewMachineRepo(db), sqlite.NewMemberRepo(db)
	clock := &fakeClock{t: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	until := clock.t.Add(-time.Minute)
	m := &domain.Machine{ID: "computer", Name: "Mac", Owner: "owner", ConfirmedOwner: "owner", NodeID: "node-id", FingerprintHash: strings.Repeat("b", 64), CreatedAt: clock.t, LastSeenAt: clock.t}
	if err := machines.Create(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := members.Create(ctx, &domain.Member{ID: "owner", Name: "alice", Role: domain.RoleMember, CreatedAt: clock.t}); err != nil {
		t.Fatal(err)
	}
	node := &domain.Agent{ID: "node-id", Name: "node", Owner: "owner", MachineID: m.ID, TokenHash: "node-hash", CreatedAt: clock.t, Runtime: domain.Runtime{RunnerInstance: "old", Away: "updating", RestartingUntil: until}}
	if err := agents.Create(ctx, node); err != nil {
		t.Fatal(err)
	}
	bus := app.NewEventBus()
	monitor := app.NewRunnerRestartMonitor(machines, agents, members, clock, bus)
	var queued domain.Event
	bus.Subscribe(func(_ context.Context, e domain.Event) { queued = e })
	if err := monitor.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if queued == nil {
		t.Fatal("did not queue expiration check")
	}
	node.Runtime = domain.Runtime{RunnerInstance: "new"}
	agents.SetRuntime(ctx, node.Name, node.Runtime)
	if len(monitor.Notices(ctx, queued).Add) != 0 {
		t.Fatal("queued expiration ignored a healthy replacement")
	}
	node.Runtime = domain.Runtime{RunnerInstance: "old", Away: "updating", RestartingUntil: until}
	agents.SetRuntime(ctx, node.Name, node.Runtime)
	m.Owner = "other-owner"
	machines.Save(ctx, m)
	if len(monitor.Notices(ctx, queued).Add) != 0 {
		t.Fatal("owner transfer sent a stale notice")
	}
}
