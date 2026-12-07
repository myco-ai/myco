package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestAgentForkNetworkErrorsKeepGeneratedBatchKey(t *testing.T) {
	for _, phase := range []string{"create", "wait"} {
		t.Run(phase, func(t *testing.T) {
			var received api.AgentForkRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/me" || r.URL.Path == "/v1/agents/source" {
					_ = json.NewEncoder(w).Encode(api.Agent{Name: "source"})
					return
				}
				if r.URL.Path == "/v1/agents/fork" {
					if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
						t.Error(err)
					}
					if phase == "wait" {
						_ = json.NewEncoder(w).Encode(api.AgentForkResult{Forks: []*api.AgentFork{{ID: "fork-demo", Name: "copy", State: "planned", MessageID: "msg-demo"}}})
						return
					}
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "unavailable", "message": "temporary failure", "retryable": true})
			}))
			defer server.Close()
			h := &harnessT{t, map[string]string{"MYCO_HUB": server.URL, "MYCO_TOKEN": "fixture-agent-token", "MYCO_CONFIG": filepath.Join(t.TempDir(), "agent.yaml")}}
			code, _, stderr := h.run("agent", "fork", "--from", "source", "--timeout", "1s")
			var out Error
			if err := json.Unmarshal([]byte(stderr), &out); err != nil {
				t.Fatal(err, stderr)
			}
			if code != ExitUnavailable || out.Code != "unavailable" || !out.Retryable || received.RequestID == "" || out.Input["request_id"] != received.RequestID || !strings.Contains(out.Suggestion, "--idempotency-key "+received.RequestID) {
				t.Fatalf("lost recovery identity or error semantics: %d %s", code, stderr)
			}
		})
	}
}

// With the owner/admin credential the CLI watches the fork record: a
// transient error is ridden out, and only "ready" is success.
func TestAgentForkAsAdminRequiresReady(t *testing.T) {
	for _, tc := range []struct{ state, errText, want string }{
		{"retired", "", "retired before it was ready"},
		{"planned", "machine could not complete the operation", "machine could not complete"},
		{"ready", "", ""},
	} {
		t.Run(tc.state, func(t *testing.T) {
			polls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/agents/source":
					_ = json.NewEncoder(w).Encode(api.Agent{Name: "source"})
				case "/v1/agents/fork":
					_ = json.NewEncoder(w).Encode(api.AgentForkResult{Forks: []*api.AgentFork{{ID: "fork-demo", Name: "copy", ForkedBy: "admin", Node: "box-machine", State: "planned", MessageID: "msg-demo"}}})
				case "/v1/agent-forks/fork-demo":
					polls++
					if polls == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						_ = json.NewEncoder(w).Encode(map[string]any{"error": "unavailable", "message": "temporary failure", "retryable": true})
						return
					}
					_ = json.NewEncoder(w).Encode(api.AgentFork{ID: "fork-demo", Name: "copy", ForkedBy: "admin", State: tc.state, Error: tc.errText})
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			h := &harnessT{t, map[string]string{"MYCO_HUB": server.URL, "MYCO_ADMIN_TOKEN": "fixture-admin", "MYCO_CONFIG": filepath.Join(t.TempDir(), "none.yaml")}}
			code, stdout, stderr := h.run("agent", "fork", "--from", "source", "--force", "--timeout", "20s")
			if tc.want == "" {
				if code != 0 || !strings.Contains(stdout, `"ready"`) {
					t.Fatalf("ready: %d %s %s", code, stdout, stderr)
				}
				return
			}
			if code != ExitError || !strings.Contains(stderr, "fork_failed") || !strings.Contains(stderr, tc.want) {
				t.Fatalf("%s reported as: %d %s %s", tc.state, code, stdout, stderr)
			}
		})
	}
}
