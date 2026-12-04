package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

func TestWorkflowProjectPreflightThroughHubAndCLI(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	first := h.client(h.register(api.RegisterRequest{Name: "first"}))
	h.register(api.RegisterRequest{Name: "later"})
	if _, err := admin.CreateProject(c, api.CreateProjectRequest{Name: "team"}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.PutProjectMember(c, "team", "first", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	def := json.RawMessage(`{"name":"project-flow","project":"team","steps":[{"id":"one","agent":"first","prompt":"p"},{"id":"two","agent":"later","prompt":"p"}]}`)
	cli := newCLI(t, h, filepath.Join(t.TempDir(), "config.yaml"))
	file := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(file, def, 0600); err != nil {
		t.Fatal(err)
	}
	check, err := admin.ValidateWorkflow(c, def)
	if err != nil || check.Valid || !strings.Contains(strings.Join(check.Problems, ";"), "step two: later") {
		t.Fatalf("validation: %+v %v", check, err)
	}
	code, out, stderr := cli.run(c, "workflow", "validate", "--file", file)
	if code == 0 || !strings.Contains(out, "step two: later") {
		t.Fatalf("CLI validation: %d %s %s", code, out, stderr)
	}
	for _, dry := range []bool{true, false} {
		args := []string{"workflow", "apply", "--file", file}
		if dry {
			args = append(args, "--dry-run")
		}
		code, _, stderr := cli.run(c, args...)
		if code != 4 || !strings.Contains(stderr, "step two: later") || !strings.Contains(stderr, "myco project add --name team --agent later") {
			t.Fatalf("CLI apply dry=%t: %d %s", dry, code, stderr)
		}
	}
	if _, err := admin.PutProjectMember(c, "team", "later", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	cli.must(c, "workflow", "apply", "--file", file)
	// A saved definition may outlive membership; reject before sending even step one.
	if _, err := admin.RemoveProjectMember(c, "team", "later"); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		_, _, err := admin.StartWorkflow(c, "project-flow", nil, dry)
		e, ok := client.AsError(err)
		if !ok || e.Code != "permission_denied" || e.Retryable || !strings.Contains(e.Message, "step two: later") {
			t.Fatalf("start dry=%t: %v", dry, err)
		}
	}
	if runs, err := admin.WorkflowRuns(c, "project-flow", false, 10); err != nil || len(runs) != 0 {
		t.Fatalf("preflight created a run: %v %v", runs, err)
	}
	if ms, err := first.Pull(c, 10, 0); err != nil || len(ms) != 0 {
		t.Fatalf("preflight sent a task: %v %v", ms, err)
	}
	// Restore membership and verify the same definition can start normally.
	if _, err := admin.PutProjectMember(c, "team", "later", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	run, _, err := admin.StartWorkflow(c, "project-flow", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if ms, err := first.Pull(c, 10, 0); err != nil || len(ms) != 1 || ms[0].Workflow != run.ID || ms[0].Project != "team" {
		t.Fatalf("member task: %v %v", ms, err)
	}
}
