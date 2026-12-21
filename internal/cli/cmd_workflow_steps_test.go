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

func TestWorkflowSingleStepActions(t *testing.T) {
	for _, action := range []string{"cancel", "retry"} {
		t.Run(action, func(t *testing.T) {
			posts := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts++
				if r.Method != "POST" || r.URL.Path != "/v1/workflow-runs/run_fixture/steps/rs_current/"+action {
					t.Errorf("wrong scope: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(api.WorkflowRun{ID: "run_fixture", Status: "running"})
			}))
			defer server.Close()
			h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": server.URL, "MYCO_TOKEN": "fixture"}}
			args := []string{"workflow", "run", action, "--id", "run_fixture", "--step", "rs_current"}
			if code, out, stderr := h.run(append(args, "--dry-run")...); code != ExitDryRun || posts != 0 || !strings.Contains(out, `"step": "rs_current"`) {
				t.Fatalf("dry run: %d %s %s", code, out, stderr)
			}
			if code, out, stderr := h.run(args...); code != ExitOK || posts != 1 || !strings.Contains(out, "run_fixture") {
				t.Fatalf("action: %d %s %s", code, out, stderr)
			}
		})
	}
}

func TestWorkflowSingleStepOldHubNoWholeRunFallback(t *testing.T) {
	posts := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		if !strings.Contains(r.URL.Path, "/steps/") {
			t.Error("fell back to whole run")
		}
		http.NotFound(w, r)
	}))
	defer s.Close()
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": s.URL, "MYCO_TOKEN": "fixture"}}
	code, _, _ := h.run("workflow", "run", "retry", "--id", "run_fixture", "--step", "work")
	if code == ExitOK || posts != 1 {
		t.Fatalf("old Hub response was replayed: code=%d posts=%d", code, posts)
	}
	code, _, _ = h.run("workflow", "run", "retry", "--id", "run_fixture", "--step", "work", "--from", "other", "--dry-run")
	if code != ExitUsage || posts != 1 {
		t.Fatal("mixed scopes accepted")
	}
}
