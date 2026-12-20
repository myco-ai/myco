package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestDedicatedAnswerNeverFallsBackOnOldHub(t *testing.T) {
	var answers, steers atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/console/messages/task/answer":
			answers.Add(1)
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"error":"not_found","message":"no route for POST /v1/console/messages/task/answer"}`))
		case "/v1/console/messages/task/steer":
			steers.Add(1)
			_, _ = w.Write([]byte(`{"id":"unsafe-steer"}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "fixture")
	_, err := c.AnswerQuestion(context.Background(), "task", api.QuestionAnswerRequest{Body: "yes", QuestionID: "question"})
	e, ok := AsError(err)
	if !ok || e.Code != "unsupported" || answers.Load() != 1 || steers.Load() != 0 {
		t.Fatalf("unsafe fallback: %v answer=%d steer=%d", err, answers.Load(), steers.Load())
	}
}

func TestSingleApprovalOldHubAndMissingRecordAreDifferent(t *testing.T) {
	for _, tc := range []struct{ message, code string }{
		{"no route for GET /v1/console/approvals/apr_fixture", "unsupported"},
		{"approval apr_fixture not found", "not_found"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"error":"not_found","message":"` + tc.message + `"}`))
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "fixture")
			_, err := c.Approval(context.Background(), "apr_fixture")
			e, ok := AsError(err)
			if !ok || e.Code != tc.code {
				t.Fatalf("lookup: %v", err)
			}
		})
	}
}
