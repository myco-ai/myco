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

func TestWorkflowRetryResumeCancelledCompatibility(t *testing.T) {
	for _, mode := range []string{"old-hub", "supported", "missing-confirmation"} {
		t.Run(mode, func(t *testing.T) {
			posts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/workflow-runs/run_fixture":
					json.NewEncoder(w).Encode(api.WorkflowRun{ID: "run_fixture", ResumeCancelledSupported: mode != "old-hub"})
				case "POST /v1/workflow-runs/run_fixture/retry":
					posts++
					var in api.WorkflowRetry
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
					}
					if in.From != "verify" || in.ResumeCancelled != (mode != "old-hub") {
						t.Errorf("request %+v", in)
					}
					out := api.WorkflowRun{ID: "run_fixture", Status: "running"}
					if mode == "supported" {
						out.Retry = &api.WorkflowRetryReport{Resumed: []string{"notes"}, SkippedUnknown: []string{"legacy"}, SkippedManual: []string{"manual"}}
					}
					json.NewEncoder(w).Encode(out)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": server.URL, "MYCO_TOKEN": "test-token"}}
			code, out, stderr := h.run("workflow", "run", "retry", "--id", "run_fixture", "--from", "verify", "--resume-cancelled")
			if code != ExitOK || posts != 1 || !strings.Contains(out, "run_fixture") {
				t.Fatalf("%d %s %s posts=%d", code, out, stderr, posts)
			}
			want := map[string]string{"old-hub": "does not support --resume-cancelled", "supported": "unknown cancellation reason", "missing-confirmation": "did not confirm --resume-cancelled"}[mode]
			if !strings.Contains(stderr, want) {
				t.Fatalf("missing warning %q: %s", want, stderr)
			}
		})
	}
}

func TestWorkflowRetryResumeCancelledSchemaAndDryRun(t *testing.T) {
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": "http://127.0.0.1:1", "MYCO_TOKEN": "test-token"}}
	for _, args := range [][]string{{"schema", "workflow", "run", "retry"}, {"workflow", "run", "retry", "--help"}} {
		code, out, stderr := h.run(args...)
		if code != ExitOK || !strings.Contains(out, "resume-cancelled") {
			t.Fatalf("%v: %d %s %s", args, code, out, stderr)
		}
	}
	code, out, stderr := h.run("workflow", "run", "retry", "--id", "run_fixture", "--from", "verify", "--resume-cancelled", "--dry-run")
	if code != ExitDryRun || !strings.Contains(out, `"resume_cancelled": true`) {
		t.Fatalf("dry run contacted hub: %d %s", code, stderr)
	}
}
