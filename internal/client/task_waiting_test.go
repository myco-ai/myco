package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTaskWaitingOldHubAndHiddenProject(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{`{"error":"not_found","message":"no route for GET /v1/tasks/waiting"}`, "unsupported"},
		{`{"error":"not_found","message":"project acme not found"}`, "not_found"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(404)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "fixture")
			_, err := c.TaskWaiting(context.Background(), "acme", "", 100)
			e, ok := AsError(err)
			if !ok || e.Code != tc.code {
				t.Fatalf("old Hub error: %v", err)
			}
		})
	}
}
