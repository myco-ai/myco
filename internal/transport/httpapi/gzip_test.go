package httpapi

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteJSONGzipCompressesBigAnswersForClientsThatAsk(t *testing.T) {
	big := map[string]string{"body": strings.Repeat("在干活 working ", 4000)}
	small := map[string]string{"ok": "yes"}
	serve := func(v any, accept string) *http.Response {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/overview", nil)
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		writeJSONGzip(rec, req, http.StatusOK, v)
		return rec.Result()
	}
	decode := func(resp *http.Response) map[string]string {
		t.Helper()
		var rd io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			rd = zr
		}
		var out map[string]string
		if err := json.NewDecoder(rd).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	resp := serve(big, "gzip, deflate, br")
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("a big answer to a client that takes gzip should be compressed, got %q", resp.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(resp.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("Vary should name Accept-Encoding, got %q", resp.Header.Get("Vary"))
	}
	if got := decode(resp); got["body"] != big["body"] {
		t.Fatal("the compressed answer does not unpack to the same JSON")
	}
	for _, accept := range []string{"", "identity", "gzip;q=0"} {
		resp := serve(big, accept)
		if resp.Header.Get("Content-Encoding") != "" {
			t.Fatalf("Accept-Encoding %q: should not be compressed", accept)
		}
		if got := decode(resp); got["body"] != big["body"] {
			t.Fatalf("Accept-Encoding %q: wrong body", accept)
		}
	}
	if resp := serve(small, "gzip"); resp.Header.Get("Content-Encoding") != "" {
		t.Fatal("a small answer is not worth compressing")
	}
}

// The App's console reads the overview with Go's default transport, which
// asks for gzip and unpacks it without the caller doing anything.
func TestGoClientReadsCompressedOverview(t *testing.T) {
	big := map[string]string{"body": strings.Repeat("x", 100<<10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSONGzip(w, r, http.StatusOK, big) }))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if !resp.Uncompressed {
		t.Fatal("the answer should have come compressed and been unpacked by the transport")
	}
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out["body"] != big["body"] {
		t.Fatalf("decode: %v", err)
	}
}
