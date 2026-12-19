package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestAckNoticeOnOldHubDoesNotQueryTaskSteers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/messages/msg_note/ack" {
			t.Errorf("unexpected task-only request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "not a task", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"id":"msg_note","type":"note","status":"acked"}}`))
	}))
	defer server.Close()
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": server.URL, "MYCO_TOKEN": "fake-agent-token"}}
	code, _, stderr := h.run("message", "ack", "--id", "msg_note")
	if code != 0 {
		t.Fatalf("ack note: exit %d: %s", code, stderr)
	}
}
