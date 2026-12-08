package httpapi_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/app"
)

// Saving a link for later: the person's read-later page is made on the
// first save, the same link (however it is written) is one record, an
// archived one comes back to the inbox, pages are listed by template, and
// the agent the person chose for the page is handed each new link.
func TestReadLaterSaveAndHandler(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	reader := h.register("reader", nil)
	other := h.register("other", nil)

	// Not a link.
	h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "hello"}).wantErr(t, 400, "invalid_argument")
	// A dry run says where it would go and changes nothing.
	d := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "https://example.com/a", "dry_run": true}).want(t, 200)
	if d.body["page_created"] != true || d.body["dry_run"] != true || !strings.HasPrefix(str(d.body, "id"), "rl-") {
		t.Fatalf("dry run: %s", d.raw)
	}
	if l := h.do("GET", "/v1/pages?template=myco/read-later", adminToken, nil).want(t, 200); len(l.body["pages"].([]any)) != 0 {
		t.Fatalf("dry run made a page: %s", l.raw)
	}

	// The first save makes the page.
	s := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "https://www.example.com/a/?utm_source=x#top", "title": "A", "source": "share"}).want(t, 201)
	page, id := str(s.body, "page", "id"), str(s.body, "id")
	if s.body["page_created"] != true || s.body["result"] != "saved" || str(s.body, "page", "template", "slug") != "myco/read-later" || s.body["handed_to"] != nil {
		t.Fatalf("first save: %s", s.raw)
	}
	rec := h.do("GET", "/v1/pages/"+page+"/data/articles/"+id, adminToken, nil).want(t, 200)
	for k, v := range map[string]string{"status": "inbox", "process": "queued", "source": "share", "title": "A", "url": "https://www.example.com/a/?utm_source=x#top"} {
		if str(rec.body, "data", k) != v {
			t.Fatalf("record %s = %q: %s", k, str(rec.body, "data", k), rec.raw)
		}
	}
	// The same link again: one record, left alone, the same page.
	again := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "http://example.com/a"}).want(t, 200)
	if again.body["result"] != "already" || str(again.body, "id") != id || str(again.body, "page", "id") != page || again.body["page_created"] != nil {
		t.Fatalf("again: %s", again.raw)
	}
	// Archived, then saved again: back in the inbox, the rest kept.
	h.do("PUT", "/v1/pages/"+page+"/data/articles/"+id, adminToken, map[string]any{"data": map[string]any{"url": "https://example.com/a", "status": "archive", "process": "done", "summary": "kept"}}).want(t, 200)
	back := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "example.com/a"}).want(t, 200)
	if back.body["result"] != "restored" {
		t.Fatalf("restored: %s", back.raw)
	}
	rec = h.do("GET", "/v1/pages/"+page+"/data/articles/"+id, adminToken, nil).want(t, 200)
	if str(rec.body, "data", "status") != "inbox" || str(rec.body, "data", "summary") != "kept" || str(rec.body, "data", "process") != "done" {
		t.Fatalf("restored record: %s", rec.raw)
	}

	// Listed by template, by app id or template id; other pages are not.
	h.doReq("POST", "/v1/pages?name=x", adminToken, zipOf(t, map[string]string{"index.html": "x"}), map[string]string{"Content-Type": "application/zip"}).want(t, 201)
	l := h.do("GET", "/v1/pages?template=myco/read-later", adminToken, nil).want(t, 200)
	if ps := l.body["pages"].([]any); len(ps) != 1 || str(ps[0], "id") != page {
		t.Fatalf("by template: %s", l.raw)
	}
	tid := str(l.body["pages"].([]any)[0], "template", "id")
	if l := h.do("GET", "/v1/pages?template="+tid, adminToken, nil).want(t, 200); len(l.body["pages"].([]any)) != 1 {
		t.Fatalf("by template id: %s", l.raw)
	}

	// Only a person chooses the page's handler; an agent cannot, nor an
	// agent that would not see the page.
	h.do("PATCH", "/v1/pages/"+page, reader, map[string]any{"handler": "reader"}).wantErr(t, 403, "permission_denied")
	h.do("PATCH", "/v1/pages/"+page, adminToken, map[string]any{"handler": "nobody"}).wantErr(t, 404, "not_found")

	// A member: their own page, and only their own agents handle it.
	link := str(h.do("POST", "/v1/members", adminToken, map[string]any{"name": "dan", "role": "admin"}).want(t, 201).body, "link")
	dan := str(h.do("POST", "/v1/console/pair", "", map[string]any{"code": link[strings.LastIndex(link, "/")+1:], "device": "test"}).want(t, 201).body, "token")
	helper := str(h.do("POST", "/v1/agents", dan, map[string]any{"name": "helper"}).want(t, 201).body, "token")
	dp := str(h.do("POST", "/v1/read-later", dan, map[string]any{"url": "https://dan.example/1"}).want(t, 201).body, "page", "id")
	if dp == page {
		t.Fatal("dan saved to the owner's page")
	}
	h.do("PATCH", "/v1/pages/"+dp, dan, map[string]any{"handler": "reader"}).wantErr(t, 403, "permission_denied")
	h.do("PATCH", "/v1/pages/"+dp, helper, map[string]any{"handler": "helper"}).wantErr(t, 403, "permission_denied")
	if p := h.do("PATCH", "/v1/pages/"+dp, dan, map[string]any{"handler": "helper"}).want(t, 200); p.body["handler"] != "helper" {
		t.Fatalf("handler: %s", p.raw)
	}

	// A new link is handed to the handler, as a task from the person.
	n := h.do("POST", "/v1/read-later", dan, map[string]any{"url": "https://example.com/b", "source": "browser"}).want(t, 201)
	if n.body["handed_to"] != "helper" {
		t.Fatalf("handed: %s", n.raw)
	}
	ms := messages(t, h.do("POST", "/v1/inbox/pull", helper, nil).want(t, 200))
	if len(ms) != 1 || ms[0]["type"] != "task" || !strings.Contains(ms[0]["body"].(string), str(n.body, "id")) || !strings.Contains(ms[0]["body"].(string), dp) {
		t.Fatalf("handler task: %v", ms)
	}
	// The handler saving a link itself is not told about it; it saves to
	// its person's page.
	if r := h.do("POST", "/v1/read-later", helper, map[string]any{"url": "https://example.com/c"}).want(t, 201); r.body["handed_to"] != nil || str(r.body, "page", "id") != dp {
		t.Fatalf("handler saves: %s", r.raw)
	}
	// Someone else's agent does not see dan's page.
	h.do("POST", "/v1/read-later", other, map[string]any{"url": "https://example.com/d", "page": dp}).wantErr(t, 404, "not_found")
	// A link to a private address (cloud metadata, localhost, the LAN) is
	// saved, but handed to dan's agent only when dan saves it: not on
	// someone else's behalf (SSRF through the agent).
	for _, u := range []string{"http://169.254.169.254/latest/meta-data", "http://127.1:8080/admin", "http://router.local/", "http://10.0.0.5/"} {
		if r := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": u, "page": dp}).want(t, 201); r.body["handed_to"] != nil {
			t.Fatalf("%s handed to dan's agent for someone else: %s", u, r.raw)
		}
	}
	if r := h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "https://example.com/public", "page": dp}).want(t, 201); r.body["handed_to"] != "helper" {
		t.Fatalf("public link from someone else: %s", r.raw)
	}
	if r := h.do("POST", "/v1/read-later", dan, map[string]any{"url": "http://192.168.1.2/notes"}).want(t, 201); r.body["handed_to"] != "helper" {
		t.Fatalf("dan's own private link: %s", r.raw)
	}
	_ = messages(t, h.do("POST", "/v1/inbox/pull", helper, nil).want(t, 200))

	// The handler removed and its name taken by someone else's agent: the
	// page has no handler, and links are not handed to the new one.
	h.do("DELETE", "/v1/agents/helper", adminToken, nil).want(t, 200)
	impostor := h.register("helper", nil)
	if p := h.do("GET", "/v1/pages/"+dp, dan, nil).want(t, 200); p.body["handler"] != nil {
		t.Fatalf("stale handler shown: %s", p.raw)
	}
	if r := h.do("POST", "/v1/read-later", dan, map[string]any{"url": "https://example.com/after"}).want(t, 201); r.body["handed_to"] != nil {
		t.Fatalf("handed to the new holder of the name: %s", r.raw)
	}
	if ms := messages(t, h.do("POST", "/v1/inbox/pull", impostor, nil).want(t, 200)); len(ms) != 0 {
		t.Fatalf("new holder of the name got dan's links: %v", ms)
	}

	// Cleared.
	if p := h.do("PATCH", "/v1/pages/"+dp, dan, map[string]any{"handler": ""}).want(t, 200); p.body["handler"] != nil {
		t.Fatalf("cleared: %s", p.raw)
	}
	// Not a read-later page.
	plain := str(h.doReq("POST", "/v1/pages?name=y", adminToken, zipOf(t, map[string]string{"index.html": "x"}), map[string]string{"Content-Type": "application/zip"}).want(t, 201).body, "id")
	h.do("POST", "/v1/read-later", adminToken, map[string]any{"url": "https://example.com/e", "page": plain}).wantErr(t, 400, "invalid_argument")
}
