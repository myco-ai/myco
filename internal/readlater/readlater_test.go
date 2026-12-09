package readlater

import (
	"testing"
	"time"
)

// Vectors shared with the read-later app (templates/src/read-later/model.ts).
func TestNormalizeVectors(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://www.Example.com/a/b/?utm_source=x&b=2&a=1#top", "example.com/a/b?a=1&b=2"},
		{"example.com", "example.com"},
		{"http://example.com:80/", "example.com"},
		{"https://news.example.org:8443/x/?fbclid=1", "news.example.org:8443/x"},
		{"https://example.com/p?q=a%20b", "example.com/p?q=a%20b"},
		{"  https://example.com/p?q=a+b  ", "example.com/p?q=a%20b"},
		{"https://example.com:443/x?GCLID=1&z=1&z=0", "example.com/x?z=1&z=0"},
		{"http://localhost:8080/a/", "localhost:8080/a"},
		{"example.com:8080/a", "example.com:8080/a"},
	}
	for _, c := range cases {
		got, err := Normalize(c.in)
		if err != nil || got != c.want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, in := range []string{"", "hello", "ftp://example.com/a", "https://intranet/x", "mailto:a@example.com", "JavaScript:alert(1)",
		"data:text/html,x", "tel:123", "file:///etc/passwd", "https://user:pw@example.com/a", "https://user@example.com/", "http://[::1]/x"} {
		if got, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) = %q, want error", in, got)
		}
	}
}

func TestArticleIDDedups(t *testing.T) {
	a, err := ArticleID("https://www.example.com/a/?utm_source=tw#x")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := ArticleID("http://example.com/a")
	if a != b || len(a) != 13 || a[:3] != "rl-" {
		t.Fatalf("ids %q %q", a, b)
	}
	// sha1("example.com") = 0caaf24ab1a0c33440c06afe99df986365b0781f
	if id, _ := ArticleID("example.com"); id != "rl-0caaf24ab1" {
		t.Fatalf("ArticleID(example.com) = %q", id)
	}
}

// Ids the app computes for the same links (templates/read-later.test.mjs).
func TestArticleIDVectors(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.Example.com/a/b/?utm_source=x&b=2&a=1#top": "rl-da7227a339",
		"example.com":                               "rl-0caaf24ab1",
		"http://example.com:80/":                    "rl-0caaf24ab1",
		"https://news.example.org:8443/x/?fbclid=1": "rl-575b7cb06d",
		"https://example.com/p?q=a%20b":             "rl-2fbbdd00e6",
		"  https://example.com/p?q=a+b  ":           "rl-2fbbdd00e6",
		"https://example.com:443/x?GCLID=1&z=1&z=0": "rl-a633e4f09d",
		"http://localhost:8080/a/":                  "rl-d90091b755",
	} {
		if got, err := ArticleID(in); err != nil || got != want {
			t.Errorf("ArticleID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestFindURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Look at this https://example.com/a?b=1, great", "https://example.com/a?b=1"},
		{"【标题】 https://mp.weixin.qq.com/s/abc。", "https://mp.weixin.qq.com/s/abc"},
		{"example.com/x", "example.com/x"},
	}
	for _, c := range cases {
		if got, ok := FindURL(c.in); !ok || got != c.want {
			t.Errorf("FindURL(%q) = %q %v, want %q", c.in, got, ok, c.want)
		}
	}
	if _, ok := FindURL("no link here"); ok {
		t.Error("found a link in plain text")
	}
}

func TestRecords(t *testing.T) {
	now := time.Date(2026, 12, 7, 8, 0, 0, 0, time.FixedZone("x", 3600))
	r := NewRecord(Save{URL: " https://a.example/x ", Title: "T", Source: SourceShare, AddedBy: "glenn", Now: now})
	if r["status"] != "inbox" || r["process"] != "queued" || r["added_at"] != "2026-12-07T07:00:00Z" || r["url"] != "https://a.example/x" || r["title"] != "T" {
		t.Fatalf("record %v", r)
	}
	if _, ok := r["note"]; ok {
		t.Fatal("empty note written")
	}
	if Resave(map[string]any{"status": "inbox"}) != nil {
		t.Fatal("inbox record changed")
	}
	got := Resave(map[string]any{"status": "archive", "title": "x"})
	if got["status"] != "inbox" || got["title"] != "x" {
		t.Fatalf("resave %v", got)
	}
}

func TestPrivateHost(t *testing.T) {
	for _, u := range []string{
		"http://localhost:8080/x", "http://169.254.169.254/latest", "http://127.0.0.1/", "http://127.1/", "http://0x7f.1/",
		"http://10.1.2.3/", "http://192.168.0.1", "172.16.0.1/a", "http://100.64.1.1/", "http://0.0.0.0/",
		"http://[::ffff:127.0.0.1]/", "http://printer.local/", "http://db.internal/", "http://app.localhost/", "javascript:alert(1)", "",
	} {
		if !PrivateHost(u) {
			t.Errorf("PrivateHost(%q) = false", u)
		}
	}
	for _, u := range []string{"https://example.com/a", "example.com/a", "http://93.184.216.34/", "https://sub.example.co.uk/x?y=1"} {
		if PrivateHost(u) {
			t.Errorf("PrivateHost(%q) = true", u)
		}
	}
}
