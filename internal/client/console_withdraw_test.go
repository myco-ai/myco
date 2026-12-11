package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleWithdrawOldHubDoesNotStopOrChangeMessage(t *testing.T) {
	for _, tc := range []struct {
		name, code, message, want string
		status                    int
	}{
		{"old hub JSON catch-all", "not_found", "no route for POST /v1/console/messages/msg_queue/withdraw", "hub_too_old", 404},
		{"old plain 404", "internal", "404 page not found", "hub_too_old", 404},
		{"old method", "internal", "method not allowed", "hub_too_old", 405},
		{"missing task", "not_found", "message msg_queue not found", "not_found", 404},
		{"different route", "not_found", "no route for POST /v1/console/messages/msg_queue/stop", "not_found", 404},
		{"claimed", "invalid_state", "task was already claimed", "invalid_state", 409},
		{"different sender", "permission_denied", "not your task", "permission_denied", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != "/v1/console/messages/msg_queue/withdraw" {
					t.Errorf("unsafe fallback request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": tc.code, "message": tc.message})
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "fixture-token")
			m, err := c.ConsoleWithdraw(context.Background(), "msg_queue")
			e, ok := AsError(err)
			if m != nil || !ok || e.Code != tc.want || calls != 1 {
				t.Fatalf("withdraw: message=%+v error=%+v calls=%d; want %s", m, err, calls, tc.want)
			}
			if tc.want == "hub_too_old" && (e.Status != 409 || e.Retryable || !strings.Contains(e.Message, "v0.24.31")) {
				t.Fatalf("missing upgrade guidance: %+v", e)
			}
		})
	}
}
