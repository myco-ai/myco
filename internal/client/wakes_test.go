package client

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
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

func TestWakeOlderSelfOnlyHubRejectsCoordinator(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"permission_denied","message":"an agent may schedule only its own wakeups","suggestion":"upgrade the Hub","retryable":false}`))
	}))
	defer h.Close()
	c, e := New(h.URL, "test-token")
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.AddWake(context.Background(), "worker", api.WakeInput{Project: "team", InSec: 60, Note: "follow up"}, false)
	ce, ok := AsError(e)
	if !ok || ce.Code != "permission_denied" || ce.Retryable || ce.Suggestion == "" {
		t.Fatalf("old Hub: %v", e)
	}
}
