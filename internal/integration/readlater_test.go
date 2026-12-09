package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// An agent the person sent a link "to read later" saves it in one command:
// the first save makes the person's read-later page, shared text with a link
// in it works, the same link is one record, and the page is found again by
// its template.
func TestReadLaterFromTheCLI(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	agent := newCLI(t, h, filepath.Join(home, "agent.yaml"))
	agent.must(c, "agent", "register", "--name", "reader")

	if out := agent.must(c, "page", "list", "--template", "myco/read-later"); !strings.Contains(out, `"pages": []`) {
		t.Fatalf("no page yet: %s", out)
	}
	// A dry run changes nothing.
	var dry map[string]any
	code, out, _ := agent.run(c, "page", "read-later", "--url", "https://example.com/a", "--dry-run")
	if err := json.Unmarshal([]byte(out), &dry); code != 10 || err != nil || !strings.Contains(out, `"rl-`) || !strings.Contains(out, `"page_created": true`) {
		t.Fatalf("dry run: %d %v %s", code, err, out)
	}

	var saved api.ReadLaterSaved
	if err := json.Unmarshal([]byte(agent.must(c, "page", "read-later", "--url", "稍后读 https://www.example.com/a/?utm_source=x 好文", "--source", "chat")), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.PageCreated || saved.Result != "saved" || saved.Page.Template == nil || saved.Page.Template.Slug != "myco/read-later" {
		t.Fatalf("saved: %+v", saved)
	}
	var rec api.PageRecord
	if err := json.Unmarshal([]byte(agent.must(c, "page", "data", "get", "--page", saved.Page.ID, "--collection", "articles", "--id", saved.ID)), &rec); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	_ = json.Unmarshal(rec.Data, &data)
	if data["url"] != "https://www.example.com/a/?utm_source=x" || data["source"] != "chat" || data["status"] != "inbox" || data["process"] != "queued" || data["note"] != "稍后读  好文" {
		t.Fatalf("record: %v", data)
	}

	var again api.ReadLaterSaved
	if err := json.Unmarshal([]byte(agent.must(c, "page", "read-later", "--url", "example.com/a")), &again); err != nil || again.Result != "already" || again.ID != saved.ID || again.Page.ID != saved.Page.ID {
		t.Fatalf("again: %v %+v", err, again)
	}
	var l api.PageList
	if err := json.Unmarshal([]byte(agent.must(c, "page", "list", "--template", "myco/read-later")), &l); err != nil || len(l.Pages) != 1 || l.Pages[0].ID != saved.Page.ID {
		t.Fatalf("list: %v %+v", err, l)
	}
	// Not a link.
	if code, _, errb := agent.run(c, "page", "read-later", "--url", "just words"); code == 0 || !strings.Contains(errb, "web link") {
		t.Fatalf("not a link: %d %s", code, errb)
	}
	// An agent cannot choose who handles the page.
	if code, _, errb := agent.run(c, "page", "set", "--page", saved.Page.ID, "--handler", "reader"); code == 0 || !strings.Contains(errb, "only a person") {
		t.Fatalf("agent sets handler: %d %s", code, errb)
	}
}
