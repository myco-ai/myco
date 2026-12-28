package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func TestBuildCoordinatorCard(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	task := func(id string, from, to domain.AgentName, age time.Duration) domain.TaskRecord {
		return domain.TaskRecord{ID: id, Project: "acme", Sender: from, Recipient: to, Status: domain.StatusAcked,
			CreatedAt: now.Add(-age), UpdatedAt: now.Add(-time.Minute), StaleAfter: 15 * time.Minute}
	}
	fresh := task("t-fresh", "lead", "coder", 10*time.Minute)
	late := task("t-late", "lead", "coder", 3*time.Hour)
	late.ExpectAt = now.Add(-30 * time.Minute)
	quiet := task("t-quiet", "lead", "tester", time.Hour)
	quiet.UpdatedAt = now.Add(-time.Hour)
	asking := task("t-ask", "lead", "docs", 2*time.Hour)
	asking.Status, asking.Asking, asking.AskingSince = domain.StatusHeld, "q1", now.Add(-40*time.Minute)
	mine := task("t-mine", "@console:alice", "lead", time.Hour)
	mine.Status, mine.Asking, mine.AskingSince = domain.StatusHeld, "q2", now.Add(-20*time.Minute)
	other := task("t-other", "coder", "tester", time.Hour) // not the coordinator's
	self := task("t-self", "lead", "lead", time.Hour)      // a heartbeat or wakeup
	elsewhere := task("t-else", "lead", "coder", time.Hour)
	elsewhere.Project = "other"
	remaining := .8
	members := []api.RosterMember{
		{Name: "lead", Kind: "agent", Online: true, Quota: api.RosterQuota{Availability: "available"}},
		{Name: "coder", Kind: "agent", Online: true, InProgress: 2, Quota: api.RosterQuota{Availability: "available"}},
		{Name: "free", Kind: "agent", Online: true, Quota: api.RosterQuota{Availability: "available", Remaining: &remaining}},
		{Name: "free-unknown", Kind: "agent", Online: true, Quota: api.RosterQuota{Availability: "unknown"}},
		{Name: "outsider", Kind: "agent", Online: true, External: true, Quota: api.RosterQuota{Availability: "available"}},
		{Name: "broke", Kind: "agent", Online: true, Quota: api.RosterQuota{Availability: "blocked"}},
		{Name: "gone", Kind: "agent", Quota: api.RosterQuota{Availability: "available"}},
		{Name: "alice", Kind: "human", Online: true},
	}
	closed := task("t-done", "lead", "coder", 5*time.Hour)
	closed.Status, closed.UpdatedAt = domain.StatusDone, now.Add(-2*time.Hour)
	c := BuildCoordinatorCard(CardInput{Coordinator: "lead", Project: "acme", Goal: "Ship it",
		Tasks: []domain.TaskRecord{fresh, late, quiet, asking, mine, other, self, elsewhere}, Closed: []domain.TaskRecord{closed}, ClosedTotal: 3,
		Members: members, Heartbeat: DefaultHeartbeatEvery, Now: now})
	var ids []string
	for _, o := range c.Open {
		ids = append(ids, o.ID)
	}
	if got := strings.Join(ids, ","); got != "t-late,t-quiet,t-ask,t-fresh" {
		t.Fatalf("open order %s", got)
	}
	if c.OpenTotal != 4 || c.Overdue != 1 || c.Stale != 1 || !c.Open[0].Overdue || !c.Open[1].Stale || c.Open[2].Status != "asking" {
		t.Fatalf("open %+v", c)
	}
	if len(c.Decisions) != 2 || c.Decisions[0].TaskID != "t-ask" || c.Decisions[0].WaitingOn != "lead" || c.Decisions[0].WaitSec != 2400 ||
		c.Decisions[1].TaskID != "t-mine" || c.Decisions[1].WaitingOn != "@console:alice" {
		t.Fatalf("decisions %+v", c.Decisions)
	}
	if len(c.Free) != 2 || c.Free[0].Name != "free" || c.Free[1].Name != "free-unknown" || len(c.Busy) != 1 || c.Busy[0].Name != "coder" || c.Unavailable != 2 {
		t.Fatalf("members free %+v busy %+v unavailable %d", c.Free, c.Busy, c.Unavailable)
	}
	if c.DoneTotal != 3 || len(c.Done) != 1 || c.Done[0].ClosedAt == nil {
		t.Fatalf("done %+v", c.Done)
	}
	for _, want := range []string{"project acme", "Goal: Ship it", "Open tasks you sent: 4 (1 overdue, 1 stale)", "t-late → coder: acked, sent 3h ago, OVERDUE by 30m",
		"STALE", "Waiting on a decision: 2", "t-ask: docs asks you; waiting for your answer for 40m", "t-mine: you asked @console:alice; waiting for their answer for 20m", "free 2: free (quota 80% left), free-unknown (quota unknown)",
		"busy 1: coder (0 queued, 2 at work", "out of quota 2", "Finished in the last 24h: 3 (latest: t-done → coder done 2h ago)", "end of state card"} {
		if !strings.Contains(c.Text, want) {
			t.Fatalf("text lacks %q:\n%s", want, c.Text)
		}
	}
	if strings.Contains(c.Text, "outsider") || strings.Contains(c.Text, "t-other") || strings.Contains(c.Text, "t-self") || strings.Contains(c.Text, "t-else") {
		t.Fatalf("text has what it should not:\n%s", c.Text)
	}
}

// However much is open, the card stays short.
func TestCoordinatorCardBounded(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	var tasks []domain.TaskRecord
	var members []api.RosterMember
	for i := 0; i < 200; i++ {
		tasks = append(tasks, domain.TaskRecord{ID: fmt.Sprintf("msg_%040d", i), Project: "acme", Sender: "lead", Recipient: domain.AgentName(fmt.Sprintf("member-with-a-long-name-%03d", i)),
			Status: domain.StatusHeld, Asking: "q", CreatedAt: now.Add(-time.Hour), UpdatedAt: now, StaleAfter: time.Hour})
		members = append(members, api.RosterMember{Name: fmt.Sprintf("member-with-a-long-name-%03d", i), Kind: "agent", Online: true, Quota: api.RosterQuota{Availability: "available"}})
	}
	c := BuildCoordinatorCard(CardInput{Coordinator: "lead", Project: "acme", Goal: strings.Repeat("g", 2000), Tasks: tasks, Members: members, Now: now})
	if len(c.Open) != api.CardMaxOpen || c.OpenTotal != 200 || len(c.Decisions) != api.CardMaxDecisions || len(c.Text) > cardMaxText+200 {
		t.Fatalf("open %d decisions %d text %d", len(c.Open), len(c.Decisions), len(c.Text))
	}
	if !strings.Contains(c.Text, "… 190 more") || !strings.Contains(c.Text, "… 195 more") || !strings.HasSuffix(c.Text, "--- end of state card ---\n") {
		t.Fatalf("text:\n%s", c.Text)
	}
}

func TestHeartbeatCandidates(t *testing.T) {
	coords := map[string][]domain.AgentName{"acme": {"lead"}}
	got := heartbeatCandidates([]domain.TaskRecord{
		{ID: "a", Project: "acme", Sender: "lead", Recipient: "lead"},           // its own heartbeat: not open work
		{ID: "b", Project: "other", Sender: "lead", Recipient: "coder"},         // a project it does not coordinate
		{ID: "c", Project: "acme", Sender: "@console:alice", Recipient: "lead"}, // given to it, no question
	}, coords)
	if len(got) != 0 {
		t.Fatalf("candidates %v", got)
	}
	// Waiting on a person's answer only: nothing it could do awake.
	got = heartbeatCandidates([]domain.TaskRecord{{ID: "d", Project: "acme", Sender: "@console:alice", Recipient: "lead", Asking: "q"}}, coords)
	if len(got) != 0 {
		t.Fatalf("waiting on a person: %v", got)
	}
	// A member asking it counts: it sent that task.
	got = heartbeatCandidates([]domain.TaskRecord{{ID: "f", Project: "acme", Sender: "lead", Recipient: "coder", Asking: "q"}}, coords)
	if !got[[2]string{"acme", "lead"}] || len(got) != 1 {
		t.Fatalf("member asks: %v", got)
	}
	got = heartbeatCandidates([]domain.TaskRecord{{ID: "e", Project: "acme", Sender: "lead", Recipient: "coder"}}, coords)
	if !got[[2]string{"acme", "lead"}] {
		t.Fatalf("sent task: %v", got)
	}
	if b := HeartbeatBody("acme", time.Hour); !strings.Contains(b, "every 1h") || !strings.Contains(b, "myco coordinator card --project acme") {
		t.Fatal(b)
	}
}

func TestOverdueTaskAlert(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	base := domain.TaskRecord{ID: "t", Project: "acme", Sender: "lead", Recipient: "coder", Status: domain.StatusAcked, CreatedAt: now.Add(-time.Hour), UpdatedAt: now, StaleAfter: time.Hour}
	kinds := func(r domain.TaskRecord) []string {
		var out []string
		for _, a := range taskAlertCandidates([]domain.TaskRecord{r}, nil, now, time.Minute) {
			out = append(out, a.Kind+"@"+a.Key)
		}
		return out
	}
	if got := kinds(base); len(got) != 0 {
		t.Fatalf("no expectation: %v", got)
	}
	r := base
	r.ExpectAt = now.Add(time.Minute)
	if got := kinds(r); len(got) != 0 {
		t.Fatalf("not yet due: %v", got)
	}
	r.ExpectAt = now.Add(-time.Minute)
	if got := kinds(r); len(got) != 1 || !strings.HasPrefix(got[0], "overdue@overdue:t:") {
		t.Fatalf("overdue: %v", got)
	}
	r.Asking = "q"
	if got := kinds(r); len(got) != 0 {
		t.Fatalf("waiting on its sender: %v", got)
	}
}
