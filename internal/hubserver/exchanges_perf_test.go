package hubserver

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/perf"
	"github.com/myco-ai/myco/internal/testutil"
)

// chatFleet is a hub as a busy App polls it: agents (all owned by one
// member), msgs messages between that member's console and the agents and
// between agents, wakes wake tasks the agents sent themselves (half of them
// by chatAgent) and autos owner automations next to as many wake
// automations, some of them due. It returns the hub, the owner's
// console name and the agent whose chat the App has open.
func chatFleet(t testing.TB, agents, msgs, wakes, autos int) (*Hub, domain.AgentName, domain.AgentName) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	timings := perf.NewTimings()
	h, err := Build(Options{DBPath: path, AdminToken: listAdmin, Policy: app.DefaultMessagePolicy(), OfficialDir: testutil.OfficialDir(t), OnlineWindow: time.Minute, FilesDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Perf: timings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	member := &domain.Member{ID: "mem-boss", Name: "boss", Role: domain.RoleOwner, CreatedAt: now}
	if err := sqlite.NewMemberRepo(db).Create(ctx, member); err != nil {
		t.Fatal(err)
	}
	console := domain.AgentName("@console:boss")
	arepo := sqlite.NewAgentRepo(db)
	name := func(i int) domain.AgentName { return domain.AgentName(fmt.Sprintf("bot-%04d", i)) }
	for i := 0; i < agents; i++ {
		a := &domain.Agent{ID: fmt.Sprintf("agent-%04d", i), Name: name(i), TokenHash: fmt.Sprintf("unusable-%04d", i), Owner: member.ID,
			CreatedAt: now, LastSeenAt: now, Binding: domain.Binding{Harness: "claude"}, Delivery: domain.Delivery{Mode: domain.DeliveryPull}}
		if err := arepo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	chat := name(0)
	mrepo := sqlite.NewMessageRepo(db)
	t0 := now.Add(-time.Duration(msgs+wakes) * time.Second)
	var batch []*domain.Message
	flush := func() {
		if len(batch) > 0 {
			if err := mrepo.CreateMany(ctx, batch); err != nil {
				t.Fatal(err)
			}
			batch = batch[:0]
		}
	}
	add := func(m *domain.Message) {
		batch = append(batch, m)
		if len(batch) == 500 {
			flush()
		}
	}
	seq := 0
	msg := func(from, to domain.AgentName, automation string) *domain.Message {
		seq++
		at := t0.Add(time.Duration(seq) * time.Second)
		return &domain.Message{ID: fmt.Sprintf("msg-%07d", seq), From: from, To: to, ThreadID: fmt.Sprintf("th-%05d", seq/4), Type: domain.TypeTask,
			Body: "work", Status: domain.StatusDone, Automation: automation, CreatedAt: at, UpdatedAt: at}
	}
	for i := 0; i < msgs; i++ {
		a := name(i % agents)
		switch i % 3 {
		case 0:
			add(msg(console, a, ""))
		case 1:
			add(msg(a, console, ""))
		default:
			add(msg(a, name((i/3+1)%agents), ""))
		}
		if i%(msgs/wakes+1) == 0 {
			w := a
			if i%2 == 0 {
				w = chat
			}
			add(msg(w, w, fmt.Sprintf("wak_%04d", i%agents)))
		}
	}
	flush()
	au := sqlite.NewAutomationRepo(db)
	for i := 0; i < 2*autos; i++ {
		a := &domain.Automation{ID: fmt.Sprintf("aut_%04d", i), Name: fmt.Sprintf("job %d", i), Owner: "boss", OwnerID: member.ID, From: console,
			To: name(i % agents), Body: "run", Cron: "0 * * * *", TZ: "UTC", Enabled: i%5 != 0, CreatedAt: now, UpdatedAt: now, NextRunAt: now.Add(time.Duration(i) * time.Minute)}
		if i%2 == 1 {
			// A wake: some one-off, put off as their agent was busy.
			a.ID, a.Kind, a.From, a.Cron = fmt.Sprintf("wak_%04d", i), "wake", a.To, ""
			if i%7 == 1 {
				a.Once, a.LastSkipReason, a.NextRunAt, a.StartsAt = true, "busy", now.Add(time.Minute), now.Add(-5*time.Minute)
			}
		}
		if err := au.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	// Two of boss's automations to it skip while it is busy; one's latest
	// run was skipped, after many sent.
	for i := 0; i < 2; i++ {
		a := &domain.Automation{ID: fmt.Sprintf("aut_busy%d", i), Name: "nightly", Owner: "boss", OwnerID: member.ID, From: console, To: chat, Body: "run",
			Cron: "0 * * * *", TZ: "UTC", SkipIfBusy: true, Enabled: true, CreatedAt: now, UpdatedAt: now, NextRunAt: now.Add(time.Hour)}
		if err := au.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 30; k++ {
			run := &domain.AutomationRun{ID: fmt.Sprintf("run_%d_%02d", i, k), AutomationID: a.ID, At: now.Add(time.Duration(k-30) * time.Hour), Trigger: "schedule", Outcome: domain.RunSent}
			if i == 0 && k == 29 {
				run.Outcome, run.Error = domain.RunSkipped, "the last task it sent is not finished"
			}
			if err := au.AddRun(ctx, run, domain.MaxAutomationRuns); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Someone who does not own it.
	if err := sqlite.NewMemberRepo(db).Create(ctx, &domain.Member{ID: "mem-carol", Name: "carol", Role: domain.RoleMember, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	// The open chat's agent has one waiting.
	if err := au.Create(ctx, &domain.Automation{ID: "wak_chat", Name: "check CI", Kind: "wake", From: chat, To: chat, Body: "run", Enabled: true, Once: true,
		LastSkipReason: "busy", CreatedAt: now, UpdatedAt: now, NextRunAt: now.Add(time.Minute), StartsAt: now.Add(-5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	return h, console, chat
}

func getStatus(t testing.TB, h *Hub, path string) []byte {
	t.Helper()
	_, _, body := requestStatements(t, h, path, listAdmin)
	return body
}

type chatPoll struct {
	name string
	path string
}

func chatPolls(console, chat domain.AgentName) []chatPoll {
	since := time.Now().Add(-30 * time.Second).UnixMilli()
	ex := "/v1/console/exchanges?a=" + string(chat) + "&b=" + strings.ReplaceAll(string(console), ":", "%3A")
	return []chatPoll{
		{"exchanges page", ex + "&limit=50"},
		{"exchanges delta", ex + fmt.Sprintf("&updated_since=%d", since)},
		{"exchanges, not owner", "/v1/console/exchanges?a=" + string(chat) + "&b=%40console%3Acarol&limit=50"},
		{"recent pairs", "/v1/console/recent?group=pair&limit=50"},
		{"recent", "/v1/console/recent?limit=50"},
	}
}

// The App polls its open chat every few seconds and the pairs list with
// it. Showing an agent's wakes in its owner's chat added reads to both:
// the agent and its owner were read twice per chat and once per pair, its
// wakes once per pair, and its waiting wakes by scanning every automation.
// A poll's statements are fixed, and do not grow with the pairs listed.
func TestChatPollStatementsAreFixed(t *testing.T) {
	want := map[string]int64{"exchanges page": 10, "exchanges delta": 10, "exchanges, not owner": 8}
	pairs := map[int]int64{}
	for _, agents := range []int{10, 40} {
		h, console, chat := chatFleet(t, agents, 40*agents, 4*agents, agents)
		for _, p := range chatPolls(console, chat) {
			total, by, body := requestStatements(t, h, p.path, listAdmin)
			if w, ok := want[p.name]; ok && total > w {
				t.Errorf("%d agents, %s: %d statements, want at most %d: %v", agents, p.name, total, w, by)
			}
			if p.name == "exchanges page" && (!strings.Contains(string(body), `"deferred_wakes"`) || !strings.Contains(string(body), `"skipped_automations"`)) {
				t.Errorf("%s: no deferred wakes or skipped automations (%d bytes)", p.name, len(body))
			}
			for name, c := range by {
				if c > 1 && !strings.Contains(name, "ListBetween") && !strings.Contains(name, "ListRecentPairs") && !strings.Contains(name, "MemberRepo.List") {
					t.Errorf("%d agents, %s: %s ran %d times: %v", agents, p.name, name, c, by)
				}
			}
			if p.name == "recent pairs" {
				pairs[agents] = total - by["MessageRepo.ListBetween: SELECT messages #e64a"] - by["MessageRepo.ListRecentPairs: SELECT messages #0b55"]
			}
		}
	}
	if pairs[40] > pairs[10] {
		t.Fatalf("pairs list: statements besides each pair's own grew with pairs: %d for 10 agents, %d for 40", pairs[10], pairs[40])
	}
}

// BenchmarkChatPoll polls a hub of production size (200 agents, 50k
// messages, 500 wakes, 400 automations) as the App does; statements/op is
// what each poll asks of the hub's one database connection.
func BenchmarkChatPoll(b *testing.B) {
	h, console, chat := chatFleet(b, 200, 50000, 500, 200)
	for _, p := range chatPolls(console, chat) {
		b.Run(strings.ReplaceAll(p.name, " ", "_"), func(b *testing.B) {
			getStatus(b, h, p.path)
			total, _, _ := requestStatements(b, h, p.path, listAdmin)
			b.ResetTimer()
			for b.Loop() {
				getStatus(b, h, p.path)
			}
			b.ReportMetric(float64(total), "statements/op")
		})
	}
}
