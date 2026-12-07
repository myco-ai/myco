package oscap

import "testing"

func TestParseTabLines(t *testing.T) {
	got := parseTabLines("Safari\thttps://example.com/a\tAn article\nArc\tfavorites://\tx\nGoogle Chrome\thttps://b.example/x?q=1\t\n\n")
	if len(got) != 2 || got[0] != (BrowserTab{"Safari", "https://example.com/a", "An article"}) || got[1] != (BrowserTab{"Google Chrome", "https://b.example/x?q=1", ""}) {
		t.Fatalf("tabs %+v", got)
	}
}
