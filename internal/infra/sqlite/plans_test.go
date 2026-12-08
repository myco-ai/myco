package sqlite

import (
	"database/sql/driver"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// The hub runs these on every pull, reply, agent listing and overview. With
// a million stored messages a scan of the table takes 0.1-0.5 s each, on the
// hub's only connection, so each must be answered from an index whose size
// follows the open backlog (or, for the recent list, read in index order).
func TestHotMessageQueriesUseIndexes(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range []struct {
		name, query, index string
		args               []any
		covering           bool   // read from the index alone
		uses               string // the index's search terms must include this
	}{
		{"after recipients (every reply, done, fail)", afterRecipientsSQL, "idx_messages_after", []any{"msg_x"}, false, ""},
		{"due recipients (dispatcher sweep)", dueRecipientsSQL, "idx_messages_open", []any{1}, false, ""},
		{"open counts (agent list, overview)", openCountsSQL, "idx_messages_open_state", nil, true, ""},
		{"recipient counters", recipientCountsSQL, "idx_messages_open_state", []any{"a"}, true, "to_agent=?"},
		// (not all the agent's open entries: a backlog can be thousands)
		{"recipient activity", recipientActivitySQL, "idx_messages_open", []any{"a"}, false, "status=?"},
		{"acked activity (agent list, overview)", ackedActivitySQL, "idx_messages_open_state", nil, true, ""},
		{"due for one agent (every pull)", `SELECT id FROM messages ` + dueForWhere + ` ORDER BY created_at, id LIMIT ?`, "idx_messages_open", []any{"a", 1, 20}, false, "to_agent=?"},
		{"open for one agent (overview)", `SELECT id FROM messages ` + listOpenWhere, "idx_messages_open_state", []any{"a", 10}, true, "to_agent=?"},
		{"recent (overview)", `SELECT id FROM messages ` + listRecentAllWhere, "idx_messages_updated", []any{50}, true, ""},
	} {
		rows, err := db.Query(`EXPLAIN QUERY PLAN `+c.query, c.args...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		// The first step is how the messages themselves are read (later
		// steps are the afterReady lookup by id and sorting). Index names
		// are compared whole: idx_messages_open is a prefix of others.
		var first []string
		if len(plan) > 0 {
			first = planIndex.FindStringSubmatch(plan[0])
		}
		if first == nil || first[2] != c.index || (first[1] != "") != c.covering || !strings.Contains(first[3], c.uses) {
			t.Errorf("%s: want %s (covering %v, using %q) first, plan is:\n  %s", c.name, c.index, c.covering, c.uses, strings.Join(plan, "\n  "))
		}
		// An agent's open list is read in order: its first ten, not a sort
		// of all it has open.
		if c.name == "open for one agent (overview)" && strings.Contains(strings.Join(plan, "\n"), "TEMP B-TREE") {
			t.Errorf("%s sorts: %s", c.name, strings.Join(plan, "\n  "))
		}
	}
}

// wakeOfAnswer: a wake's own reply or progress (self-addressed) is kept by
// finding the task it answers by its id, one lookup per such row.
const wakeOfAnswer = "sqlite_autoindex_messages_1"

// planIndex reads a plan step: covering or not, the index, its search terms.
var planIndex = regexp.MustCompile(`USING (COVERING )?INDEX (\S+)(?: \(([^)]*)\))?`)

// The recent lists and a pair's messages are read in index order and stop
// once the page is full: a GROUP BY over every message, or reading all of a
// pair's messages to sort them, grows with the hub and runs on every
// refresh of the App (34k messages: 15-45 ms; 100k: 50-200 ms).
func TestRecentListsReadIndexesInOrder(t *testing.T) {
	db, err := OpenTimed(":memory:", Timing{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := NewMessageRepo(db)
	ctx := t.Context()
	console := "@console:"
	cases := []struct {
		name string
		run  func()
		// want: every plan of a statement on messages uses one of these,
		// and none sorts or scans the table
		want []string
	}{
		{"recent (no filter)", func() { r.ListRecentThreads(ctx, domain.RecentFilter{Limit: 30}) }, []string{"idx_messages_recent"}},
		{"recent, older page", func() { r.ListRecentThreads(ctx, domain.RecentFilter{Limit: 30, Before: 1}) }, []string{"idx_messages_recent", "idx_messages_thread_parties", "idx_messages_from_recent", "idx_messages_to_recent"}},
		{"conversations", func() {
			r.ListRecentThreads(ctx, domain.RecentFilter{SenderPrefix: console, Skip: []domain.AgentName{"n"}, Limit: 30})
		},
			[]string{"idx_messages_recent", "idx_messages_thread_parties", "idx_messages_from_recent", "idx_messages_to_recent"}},
		{"conversations of an agent", func() {
			r.ListRecentThreads(ctx, domain.RecentFilter{SenderPrefix: console, Match: []domain.AgentName{"a"}, Limit: 30})
		}, []string{"idx_messages_recent", "idx_messages_thread_parties", "idx_messages_from_recent", "idx_messages_to_recent"}},
		{"pairs", func() {
			r.ListRecentPairs(ctx, domain.RecentFilter{AllPairs: true, Skip: []domain.AgentName{"admin"}, Limit: 30})
		},
			[]string{"idx_messages_recent", "idx_messages_from", "idx_messages_to_recent"}},
		{"between", func() { r.ListBetween(ctx, "a", "b", 5, 20) }, []string{"idx_messages_from", "INTEGER PRIMARY KEY"}},
		{"wakes", func() { r.ListWakes(ctx, "a", nil, 5, 20) }, []string{"idx_messages_from", wakeOfAnswer}},
		{"some wakes", func() { r.ListWakes(ctx, "a", []string{"wak_1", "wak_2"}, 5, 20) }, []string{"idx_messages_from", wakeOfAnswer}},
		// Not the agent's whole inbox (idx_messages_to_updated): what it sent
		// since, and its open tasks.
		{"wakes since", func() { r.ListWakesSince(ctx, "a", nil, 5, 20) }, []string{"idx_messages_from_updated", "idx_messages_open", "idx_messages_inbox", "INTEGER PRIMARY KEY", wakeOfAnswer}},
		{"some wakes since", func() { r.ListWakesSince(ctx, "a", []string{"wak_1"}, 5, 20) }, []string{"idx_messages_from_updated", "idx_messages_open", "idx_messages_inbox", "INTEGER PRIMARY KEY", wakeOfAnswer}},
		{"wakes of several", func() { r.ListWakesOf(ctx, []domain.AgentName{"a", "b"}, 20) }, []string{"idx_messages_from", "INTEGER PRIMARY KEY", wakeOfAnswer}},
	}
	// Some rows, so that each list has pairs and threads to look at.
	t0 := time.Unix(1_800_000_000, 0)
	for i, p := range [][2]string{{"a", "b"}, {"b", "a"}, {console + "x", "a"}, {"a", "c"}} {
		m, err := domain.NewMessage(fmt.Sprintf("m%d", i), domain.AgentName(p[0]), domain.AgentName(p[1]), domain.TypeTask, "x", "", "", "", t0.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Create(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	type stmt struct {
		q    string
		args []any
	}
	for _, c := range cases {
		var got []stmt
		statementHook = func(q string, args []driver.NamedValue) {
			s := stmt{q: q}
			for _, a := range args {
				s.args = append(s.args, a.Value)
			}
			got = append(got, s)
		}
		c.run()
		statementHook = nil
		if len(got) == 0 {
			t.Fatalf("%s: ran nothing", c.name)
		}
		for _, s := range got {
			rows, err := db.Query(`EXPLAIN QUERY PLAN `+s.q, s.args...)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			rows.Close()
			for _, step := range plan {
				bad := step == "SCAN messages" || strings.HasPrefix(step, "SCAN messages ") && !strings.Contains(step, "idx_messages_recent") && !strings.Contains(step, "idx_messages_thread_parties") ||
					strings.Contains(step, "TEMP B-TREE FOR GROUP BY") || strings.Contains(step, "TEMP B-TREE FOR ORDER BY") && !slices.Contains([]string{"conversations of an agent", "between", "wakes since", "some wakes since", "wakes of several"}, c.name)
				used := !strings.Contains(step, "messages") || strings.Contains(step, "subquery")
				for _, w := range c.want {
					used = used || strings.Contains(step, w)
				}
				if bad || !used {
					t.Errorf("%s: %q in plan:\n  %s\n  for %s", c.name, step, strings.Join(plan, "\n  "), s.q)
				}
			}
		}
	}
}

// The App's chat reads its agent's wakes and its person's skip-if-busy
// automations to it on every poll: from idx_automations_to and the runs'
// index, not every automation of the hub.
func TestChatAutomationsReadOneChat(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	r := NewAutomationRepo(db)
	now := time.Unix(1_800_000_000, 0)
	for i, a := range []*domain.Automation{
		{ID: "wak_1", Kind: "wake", From: "a", To: "a"},
		{ID: "wak_2", Kind: "wake", From: "a", To: "b"},
		{ID: "aut_3", From: "@console:x", To: "a", SkipIfBusy: true},
		{ID: "aut_4", From: "@console:x", To: "a"},
		{ID: "aut_5", From: "@console:y", To: "a", SkipIfBusy: true},
	} {
		a.Name, a.Body, a.Enabled, a.CreatedAt, a.UpdatedAt = fmt.Sprint(i), "x", true, now, now
		if err := r.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 3; k++ {
			if err := r.AddRun(ctx, &domain.AutomationRun{ID: fmt.Sprintf("%s-%d", a.ID, k), AutomationID: a.ID, At: now.Add(time.Duration(k) * time.Minute), Outcome: domain.RunSent}, 10); err != nil {
				t.Fatal(err)
			}
		}
	}
	ids := func(as []*domain.Automation, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range as {
			out = append(out, a.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(r.WakesTo(ctx, "a")); got != "wak_1" {
		t.Fatalf("wakes to a: %s", got)
	}
	if got := ids(r.SkipIfBusy(ctx, "@console:x", "a")); got != "aut_3" {
		t.Fatalf("skip if busy: %s", got)
	}
	runs, err := r.RunsOf(ctx, []string{"aut_3", "aut_5"}, 2)
	if err != nil || len(runs) != 2 || len(runs["aut_3"]) != 2 || runs["aut_3"][0].ID != "aut_3-2" || runs["aut_5"][1].ID != "aut_5-1" {
		t.Fatalf("runs of: %+v %v", runs, err)
	}
	var stmts []string
	var args [][]any
	statementHook = func(q string, a []driver.NamedValue) {
		stmts = append(stmts, q)
		var v []any
		for _, x := range a {
			v = append(v, x.Value)
		}
		args = append(args, v)
	}
	r.WakesTo(ctx, "a")
	r.SkipIfBusy(ctx, "@console:x", "a")
	r.RunsOf(ctx, []string{"aut_3", "aut_5"}, 20)
	statementHook = nil
	for i, q := range stmts {
		rows, err := db.Query(`EXPLAIN QUERY PLAN `+q, args[i]...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		for _, step := range plan {
			if strings.HasPrefix(step, "SCAN automations") || strings.HasPrefix(step, "SCAN automation_runs") {
				t.Errorf("scan in plan:\n  %s\n  for %s", strings.Join(plan, "\n  "), q)
			}
		}
		if !strings.Contains(strings.Join(plan, " "), "idx_automations_to") && !strings.Contains(strings.Join(plan, " "), "idx_automation_runs") {
			t.Errorf("plan:\n  %s\n  for %s", strings.Join(plan, "\n  "), q)
		}
	}
}
