package integration_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type cardClock struct{ at atomic.Int64 }

func (c *cardClock) Now() time.Time          { return time.Unix(0, c.at.Load()).UTC() }
func (c *cardClock) advance(d time.Duration) { c.at.Add(int64(d)) }

// A project coordinator's state card lists what it sent (with --expect,
// overdue once that time passes), and the Hub wakes it with a heartbeat
// while work is open, one at a time, never when nothing is open.
func TestCoordinatorCardExpectAndHeartbeat(t *testing.T) {
	c := ctx(t)
	clock := &cardClock{}
	start := time.Date(2030, 1, 2, 9, 0, 0, 0, time.UTC)
	clock.at.Store(start.UnixNano())
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), clock)
	leadToken := h.register(api.RegisterRequest{Name: "lead", Binding: api.Binding{Harness: "claude"}})
	lead := h.client(leadToken)
	worker := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude"}}))
	idle := h.client(h.register(api.RegisterRequest{Name: "idle", Binding: api.Binding{Harness: "claude"}}))
	for _, a := range []*client.Client{worker, idle} {
		if err := a.ReportRuntime(c, api.Runtime{CLI: "claude", Model: "opus"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.admin().CreateProject(c, api.CreateProjectRequest{Name: "acme", Goal: "Ship the v2 importer"}); err != nil {
		t.Fatal(err)
	}
	coord := "coordinator"
	for _, name := range []string{"lead", "worker", "idle"} {
		r := api.ProjectMemberRequest{}
		if name == "lead" {
			r.Role = &coord
		}
		if _, err := h.admin().PutProjectMember(c, "acme", name, r); err != nil {
			t.Fatal(err)
		}
	}

	// --expect is kept and returned; a note cannot carry one.
	sent, err := lead.Send(c, api.SendRequest{To: "worker", Type: "task", Body: "import the CSV files", Project: "acme", ExpectSec: 3600}, false)
	if err != nil {
		t.Fatal(err)
	}
	if sent.ExpectAt == nil || !sent.ExpectAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("expect_at %v", sent.ExpectAt)
	}
	if _, err := lead.Send(c, api.SendRequest{To: "worker", Type: "note", Body: "fyi", ExpectSec: 3600}, false); err == nil {
		t.Fatal("a note took --expect")
	}
	if _, err := lead.Send(c, api.SendRequest{To: "worker", Type: "task", Body: "x", ExpectSec: 5}, true); err == nil {
		t.Fatal("expect_sec 5 accepted")
	}

	cards, err := lead.CoordinatorCards(c, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(cards.Cards) != 1 || len(cards.Coordinates) != 1 {
		t.Fatalf("cards %+v", cards)
	}
	card := cards.Cards[0]
	if card.Goal != "Ship the v2 importer" || card.OpenTotal != 1 || card.Open[0].ID != sent.Message.ID || card.Open[0].Overdue || card.Open[0].ExpectAt == nil {
		t.Fatalf("card %+v", card)
	}
	if card.HeartbeatEverySec != 2700 || !strings.Contains(card.Text, "coordinator state card: project acme") || strings.Contains(card.Text, "import the CSV") {
		t.Fatalf("card text %q", card.Text)
	}
	// All projects it coordinates, without --project.
	if all, err := lead.CoordinatorCards(c, ""); err != nil || len(all.Cards) != 1 {
		t.Fatalf("all cards %+v %v", all, err)
	}
	// A member that coordinates nothing has no card (and no error).
	if none, err := worker.CoordinatorCards(c, "acme"); err != nil || len(none.Cards) != 0 || len(none.Coordinates) != 0 {
		t.Fatalf("worker cards %+v %v", none, err)
	}

	// Two hours on: overdue on the card and the board, and in task alerts.
	clock.advance(2 * time.Hour)
	card = mustCard(t, lead)
	if card.Overdue != 1 || !card.Open[0].Overdue || !strings.Contains(card.Text, "OVERDUE") {
		t.Fatalf("overdue card %+v", card)
	}
	board, err := lead.TaskBoard(c, "", false, 0)
	if err != nil || len(board.Tasks) != 1 || !board.Tasks[0].Overdue || board.Tasks[0].ExpectAt == nil {
		t.Fatalf("board %+v %v", board, err)
	}
	if err := h.h.TaskMonitor.Tick(c); err != nil {
		t.Fatal(err)
	}
	msgs, err := lead.Pull(c, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Type != "note" || !strings.Contains(msgs[0].Body, "past the time you expected it finished") {
		t.Fatalf("overdue alert %+v", msgs)
	}
	// That note woke it: no heartbeat yet.
	if hb := heartbeats(t, h, lead); len(hb) != 0 {
		t.Fatalf("heartbeat right after a note: %+v", hb)
	}

	// Nothing for longer than the interval: one heartbeat, from itself.
	clock.advance(46 * time.Minute)
	if err := h.h.TaskMonitor.Tick(c); err != nil {
		t.Fatal(err)
	}
	hb := heartbeats(t, h, lead)
	if len(hb) != 1 || hb[0].From != "lead" || hb[0].Project != "acme" || hb[0].Type != "task" {
		t.Fatalf("heartbeat %+v", hb)
	}
	// Coordination statistics leave heartbeats out.
	if db, err := sqlite.Open(h.db); err != nil {
		t.Fatal(err)
	} else {
		timings, err := sqlite.NewCoordinationRepo(db).TaskTimings(c, domain.CoordinationFilter{Since: start.Add(-time.Hour), Until: start.Add(24 * time.Hour), Agent: "lead"})
		db.Close()
		if err != nil || len(timings) != 1 || timings[0].ID != sent.Message.ID {
			t.Fatalf("stats tasks %+v %v", timings, err)
		}
	}
	// Still open: no second one, even much later.
	clock.advance(2 * time.Hour)
	if err := h.h.TaskMonitor.Tick(c); err != nil {
		t.Fatal(err)
	}
	if again := heartbeats(t, h, lead); len(again) != 1 {
		t.Fatalf("second heartbeat while the first is open: %d", len(again))
	}
	// inbox wait carries the card in front.
	env := newCLI(t, h, filepath.Join(t.TempDir(), "config.yaml"))
	env.env["MYCO_TOKEN"] = leadToken
	delete(env.env, "MYCO_ADMIN_TOKEN")
	env.env["HOME"] = t.TempDir()
	code, out, stderr := env.run(c, "inbox", "wait", "--timeout", "5s", "--format", "json")
	var waited struct {
		CoordinatorCard string `json:"coordinator_card"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &waited) != nil || !strings.Contains(waited.CoordinatorCard, "project acme") {
		t.Fatalf("inbox wait: %d %s %s", code, out, stderr)
	}
	code, out, stderr = env.run(c, "coordinator", "card", "--project", "acme")
	if code != 0 || !strings.Contains(out, "OVERDUE") {
		t.Fatalf("coordinator card: %d %s %s", code, out, stderr)
	}
	// The heartbeat answered and the task done: nothing open, no heartbeat.
	got, err := lead.Pull(c, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range got {
		if m.ID == hb[0].ID {
			if err := lead.Ack(c, m.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := lead.Reply(c, m.ID, "chased worker", false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := worker.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := worker.Ack(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Reply(c, sent.Message.ID, "imported", false); err != nil {
		t.Fatal(err)
	}
	card = mustCard(t, lead)
	if card.OpenTotal != 0 || card.DoneTotal != 1 || card.Done[0].ID != sent.Message.ID {
		t.Fatalf("done card %+v", card)
	}
	clock.advance(3 * time.Hour)
	if err := h.h.TaskMonitor.Tick(c); err != nil {
		t.Fatal(err)
	}
	if after := heartbeats(t, h, lead); len(after) != 1 {
		t.Fatalf("heartbeat with nothing open: %d", len(after))
	}

	// Heartbeat settings: coordinators and the owner; dry runs keep nothing.
	if _, err := worker.CoordinatorHeartbeat(c, "acme", &api.CoordinatorHeartbeatRequest{EverySec: 3600}, false); err == nil {
		t.Fatal("ordinary member set the heartbeat")
	}
	if _, err := lead.CoordinatorHeartbeat(c, "acme", &api.CoordinatorHeartbeatRequest{EverySec: 60}, false); err == nil {
		t.Fatal("1m heartbeat accepted")
	}
	if p, err := lead.CoordinatorHeartbeat(c, "acme", &api.CoordinatorHeartbeatRequest{EverySec: 0}, true); err != nil || p.EverySec != 0 {
		t.Fatalf("dry off %+v %v", p, err)
	}
	if p, err := lead.CoordinatorHeartbeat(c, "acme", nil, false); err != nil || p.EverySec != 2700 || !p.Default {
		t.Fatalf("default %+v %v", p, err)
	}
	code, out, stderr = env.run(c, "coordinator", "heartbeat", "set", "--project", "acme", "--every", "1h")
	if code != 0 {
		t.Fatalf("heartbeat set: %d %s %s", code, out, stderr)
	}
	if p, err := lead.CoordinatorHeartbeat(c, "acme", nil, false); err != nil || p.EverySec != 3600 || p.Default {
		t.Fatalf("set %+v %v", p, err)
	}

	// An older Hub: unsupported.
	rw := func(r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/coordinator/") {
			r.URL.Path = "/v1/not-yet/card"
		}
	}
	h.rewrite.Store(&rw)
	defer h.rewrite.Store(nil)
	if _, err := lead.CoordinatorCards(c, "acme"); err == nil {
		t.Fatal("old hub answered")
	} else if ce, ok := client.AsError(err); !ok || ce.Code != "unsupported" {
		t.Fatalf("old hub error %v", err)
	}
}

func mustCard(t *testing.T, c *client.Client) api.CoordinatorCard {
	t.Helper()
	out, err := c.CoordinatorCards(ctx(t), "acme")
	if err != nil || len(out.Cards) != 1 {
		t.Fatalf("card %+v %v", out, err)
	}
	return out.Cards[0]
}

// heartbeats are the heartbeat tasks sent to lead so far.
func heartbeats(t *testing.T, h *hub, _ *client.Client) []api.Message {
	t.Helper()
	db, err := sqlite.Open(h.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx(t), `SELECT id,from_agent,project,type,status FROM messages WHERE to_agent='lead' AND body LIKE 'Coordinator heartbeat for project%' ORDER BY created_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []api.Message
	for rows.Next() {
		var m api.Message
		if err := rows.Scan(&m.ID, &m.From, &m.Project, &m.Type, &m.Status); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}
