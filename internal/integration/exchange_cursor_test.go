package integration_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

func TestReassignedTaskCanBeConfirmedFromOriginalThread(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	h.register(api.RegisterRequest{Name: "old"})
	h.register(api.RegisterRequest{Name: "new"})
	token, err := h.admin().CreateConsoleToken(c, "reassign-app")
	if err != nil {
		t.Fatal(err)
	}
	viewer := h.client(token.Token)
	d := newAppDevice(t, h.url, token.Token)
	sent, err := viewer.ConsoleSend(c, api.SendRequest{To: "old", Body: "queued handoff"})
	if err != nil {
		t.Fatal(err)
	}
	if sent.Message.Status != "queued" {
		t.Fatalf("fixture must remain unclaimed: %s", sent.Message.Status)
	}
	if _, err = viewer.ReassignMessage(c, sent.Message.ID, api.ReassignRequest{To: "new"}, false); err != nil {
		t.Fatal(err)
	}
	path := "/app/hubs/" + d.hub + "/exchanges?a=" + url.QueryEscape(sent.Message.From) + "&b=old&updated_since=1"
	code, _, raw := d.do("GET", path, nil)
	var changes api.Exchange
	if code != 200 || json.Unmarshal(raw, &changes) != nil {
		t.Fatalf("old exchange: %d %s", code, raw)
	}
	for _, m := range changes.Messages {
		if m.ID == sent.Message.ID {
			t.Fatal("reassignment must leave the original exchange without a tombstone")
		}
	}
	code, _, raw = d.do("GET", "/app/hubs/"+d.hub+"/threads/"+sent.Message.ThreadID, nil)
	var thread api.MessageList
	if code != 200 || json.Unmarshal(raw, &thread) != nil {
		t.Fatalf("original sender's thread: %d %s", code, raw)
	}
	for _, m := range thread.Messages {
		if m.ID == sent.Message.ID && m.To == "new" {
			return
		}
	}
	t.Fatal("the original sender cannot confirm the task's new recipient from its thread")
}

func TestExchangeCursorPages(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprint("same_ms=", same), func(t *testing.T) {
			c := ctx(t)
			path := filepath.Join(t.TempDir(), "hub.db")
			h := startHub(t, path, app.DefaultMessagePolicy())
			h.register(api.RegisterRequest{Name: "lead"})
			h.register(api.RegisterRequest{Name: "box"})
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			for i := 0; i < 1201; i++ {
				at := int64(10000 + i)
				if same {
					at = 10000
				}
				id := fmt.Sprintf("msg_%04d", i)
				if _, err = tx.Exec(`INSERT INTO messages (id,from_agent,to_agent,thread_id,type,body,status,created_at,updated_at) VALUES (?,'lead','box',?,'note','hello','done',?,?)`, id, id, at, at); err != nil {
					t.Fatal(err)
				}
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			ids := map[string]bool{}
			cursor := ""
			pages := 0
			for {
				p, err := h.admin().ExchangesSince(c, "lead", "box", 1000, cursor)
				if err != nil {
					t.Fatal(err)
				}
				pages++
				if p.CursorVersion != 1 || p.Since != 1000 {
					t.Fatalf("capability: %+v", p)
				}
				for _, m := range p.Messages {
					if ids[m.ID] {
						t.Fatalf("duplicate %s", m.ID)
					}
					ids[m.ID] = true
				}
				if !p.More {
					if p.NextCursor != "" {
						t.Fatal("final cursor")
					}
					break
				}
				if p.NextCursor == "" || p.NextCursor == cursor || pages > 3 {
					t.Fatal("cursor did not advance")
				}
				cursor = p.NextCursor
			}
			if len(ids) != 1201 || pages != 3 {
				t.Fatalf("count=%d pages=%d", len(ids), pages)
			}
			// An existing caller supplies no cursor; history paging and the cap stay intact.
			legacy, err := h.admin().ExchangesSince(c, "lead", "box", 1000)
			if err != nil || len(legacy.Messages) != 500 || !legacy.More {
				t.Fatalf("old call: %v %+v", err, legacy)
			}
			history, err := h.admin().Exchanges(c, "lead", "box", 0, 20)
			if err != nil || len(history.Messages) != 20 || history.Since != 0 || history.NextCursor != "" {
				t.Fatalf("history: %v %+v", err, history)
			}
			for _, args := range [][3]string{{"box", "lead", legacy.NextCursor}, {"lead", "box", "broken"}} {
				if _, err = h.admin().ExchangesSince(c, args[0], args[1], 1000, args[2]); err == nil {
					t.Fatal("cursor scope/malformed must fail")
				}
			}
			if _, err = h.admin().ExchangesSince(c, "lead", "box", 999, legacy.NextCursor); err == nil {
				t.Fatal("since mismatch accepted")
			}
			if _, err = h.client("").ExchangesSince(c, "lead", "box", 1000, legacy.NextCursor); err == nil {
				t.Fatal("cursor bypassed auth")
			}
		})
	}
}

func TestExchangeCursorConcurrentUpdates(t *testing.T) {
	c := ctx(t)
	path := filepath.Join(t.TempDir(), "hub.db")
	h := startHub(t, path, app.DefaultMessagePolicy())
	h.register(api.RegisterRequest{Name: "lead"})
	h.register(api.RegisterRequest{Name: "box"})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 0; i < 601; i++ {
		id := fmt.Sprintf("msg_%04d", i)
		if _, err = tx.Exec(`INSERT INTO messages(id,from_agent,to_agent,thread_id,type,body,status,created_at,updated_at,active_at) VALUES (?,'lead','box',?,'task','old','acked',2000,2000,10000)`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, err := h.admin().ExchangesSince(c, "lead", "box", 5000)
	if err != nil || len(first.Messages) != 500 || !first.More {
		t.Fatalf("activity-only first: %v %+v", err, first)
	}
	// Both a read and an unread row move beyond the fixed first-page boundary.
	time.Sleep(3 * time.Millisecond)
	at := time.Now().UnixMilli()
	if _, err = db.Exec(`UPDATE messages SET updated_at=?,active_at=?,body='new' WHERE id IN ('msg_0000','msg_0600')`, at, at); err != nil {
		t.Fatal(err)
	}
	rest, err := h.admin().ExchangesSince(c, "lead", "box", 5000, first.NextCursor)
	if err != nil || rest.More || len(rest.Messages) != 100 {
		t.Fatalf("bounded rest: %v %+v", err, rest)
	}
	for _, m := range rest.Messages {
		if m.ID == "msg_0000" || m.ID == "msg_0600" {
			t.Fatal("post-boundary update leaked")
		}
	}
	// Do not advance from a partial page; the next complete batch's overlap
	// includes BOTH updated rows, including the one not read in the old batch.
	// Exercise the actual checkpoint rule, rather than choosing a timestamp
	// after the fact: max received updated_at minus the overlap.
	mark := int64(0)
	for _, page := range []*api.Exchange{first, rest} {
		for _, m := range page.Messages {
			if m.UpdatedAt.UnixMilli() > mark {
				mark = m.UpdatedAt.UnixMilli()
			}
		}
	}
	seenNew := map[string]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		next, err := h.admin().ExchangesSince(c, "lead", "box", max(int64(1), mark-2000), cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range next.Messages {
			if m.Body == "new" {
				seenNew[m.ID] = true
			}
		}
		if !next.More {
			break
		}
		if pages > 3 {
			t.Fatal("next batch never finished")
		}
		cursor = next.NextCursor
	}
	if len(seenNew) != 2 {
		t.Fatalf("concurrent updates lost: %v", seenNew)
	}

}

func TestExchangeCursorWakeMergeAndScope(t *testing.T) {
	x := newChatHub(t)
	c := ctx(t)
	x.at(2 * time.Minute)
	db, err := sql.Open("sqlite", x.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	at := x.start.Add(time.Minute).UnixMilli()
	for i := 0; i < 1200; i++ {
		id := fmt.Sprintf("msg_merge_%04d", i)
		from, to, auto := "bob-claude", "@console:bob", ""
		switch i % 3 {
		case 1:
			to = "bob-claude"
			auto = "wak_visible"
		case 2:
			to = "bob-claude"
			auto = "aut_private"
		}
		if _, err = tx.Exec(`INSERT INTO messages(id,from_agent,to_agent,thread_id,type,body,status,created_at,updated_at,automation) VALUES (?,?,?,?,'note','fixture','done',?,?,?)`, id, from, to, id, at, at, auto); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	p, err := x.bob.ExchangesSince(c, "bob-claude", "@console:bob", at-1)
	if err != nil || !p.More || len(p.Messages) != 500 {
		t.Fatalf("first merged: %v %+v", err, p)
	}
	if _, err = x.carol.ExchangesSince(c, "bob-claude", "@console:bob", at-1, p.NextCursor); err == nil {
		t.Fatal("cursor granted another member access")
	}
	p2, err := x.bob.ExchangesSince(c, "bob-claude", "@console:bob", at-1, p.NextCursor)
	if err != nil || p2.More || len(p2.Messages) != 300 {
		t.Fatalf("second merged: %v %+v", err, p2)
	}
	seen := map[string]bool{}
	for _, page := range []*api.Exchange{p, p2} {
		for _, m := range page.Messages {
			if seen[m.ID] || m.Automation == "aut_private" {
				t.Fatalf("duplicate/private %s", m.ID)
			}
			seen[m.ID] = true
		}
	}
	if len(seen) != 800 {
		t.Fatalf("merged count %d", len(seen))
	}
	// The same self-pair can match both branches; SQL must not return it twice.
	self, err := x.bob.ExchangesSince(c, "bob-claude", "bob-claude", at-1)
	if err != nil || len(self.Messages) != 500 || !self.More {
		t.Fatalf("self pair: %v %+v", err, self)
	}
}
