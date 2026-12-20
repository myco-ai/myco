package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestNativeApprovalRequiresLiveQuestionAcknowledgement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in api.ReplyRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		if !in.Ask || !in.AskRunning {
			t.Error("not a live question")
		}
		_ = json.NewEncoder(w).Encode(api.MessageResult{Message: api.Message{ID: "old-question"}})
	}))
	defer server.Close()
	c, err := New(server.URL, "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	q, err := c.AskRunning(context.Background(), "task", "Approve once?")
	if err == nil || q != nil || !strings.Contains(err.Error(), "did not confirm") {
		t.Fatalf("old Hub treated as supported: %+v %v", q, err)
	}
}
