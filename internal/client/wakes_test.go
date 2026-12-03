package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWakeOldHubUnsupported(t *testing.T) {
	h := httptest.NewServer(http.NotFoundHandler())
	defer h.Close()
	c, err := New(h.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	_, e := c.Wakes(context.Background(), "")
	ce, ok := AsError(e)
	if !ok || ce.Code != "unsupported" || ce.Retryable || ce.Suggestion == "" {
		t.Fatalf("old Hub: %+v", e)
	}
	// A missing wake on a current Hub remains not_found, rather than demanding an upgrade.
	h2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":"not_found","message":"wake not found"}`))
	}))
	defer h2.Close()
	c2, err := New(h2.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	_, e = c2.Wake(context.Background(), "missing")
	ce, ok = AsError(e)
	if !ok || ce.Code != "not_found" {
		t.Fatalf("missing wake: %+v", e)
	}
}
