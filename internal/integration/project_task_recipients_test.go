package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

func TestProjectTaskRecipientsThroughHubAndCLI(t *testing.T) {
	home, c := isolatedHome(t), ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	profiles := map[string]*cliEnv{}
	clients := map[string]*client.Client{}
	for _, name := range []string{"lead", "worker", "outsider"} {
		path := filepath.Join(home, name+".yaml")
		profiles[name] = newCLI(t, h, path)
		profiles[name].must(c, "agent", "register", "--name", name)
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		clients[name] = h.client(cfg.Token)
	}
	if _, err := admin.CreateProject(c, api.CreateProjectRequest{Name: "team"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lead", "worker"} {
		if _, err := admin.PutProjectMember(c, "team", name, api.ProjectMemberRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error) {
		t.Helper()
		e, ok := client.AsError(err)
		if !ok || e.Code != "permission_denied" || e.Retryable || !strings.Contains(e.Message, "outsider is not a member of project team") {
			t.Fatalf("expected non-retryable membership refusal: %v", err)
		}
	}
	for _, dry := range []bool{true, false} {
		_, err := clients["lead"].Send(c, api.SendRequest{To: "outsider", Project: "team", Body: "refuse"}, dry)
		denied(err)
	}
	code, _, stderr := profiles["lead"].run(c, "message", "send", "--to", "outsider", "--project", "team", "--body", "refuse", "--dry-run")
	if code != 4 || !strings.Contains(stderr, `"error":"permission_denied"`) || !strings.Contains(stderr, `"retryable":false`) {
		t.Fatalf("CLI dry run: %d %s", code, stderr)
	}
	if _, err := admin.SetAlias(c, "other-alias", "outsider", false); err != nil {
		t.Fatal(err)
	}
	_, err := clients["lead"].Send(c, api.SendRequest{To: "other-alias", Project: "team", Body: "alias"}, false)
	denied(err)
	_, err = admin.ConsoleSend(c, api.SendRequest{To: "outsider", Project: "team", Body: "human task"})
	denied(err)
	task, err := clients["lead"].Send(c, api.SendRequest{To: "worker", Project: "team", Body: "member task"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		_, err := clients["lead"].Send(c, api.SendRequest{To: "outsider", ThreadID: task.Message.ThreadID, Body: "inherited project"}, dry)
		denied(err)
		_, err = clients["lead"].ReassignMessage(c, task.Message.ID, api.ReassignRequest{To: "outsider"}, dry)
		denied(err)
	}
	// A person's reply address has no agent membership; returns still work.
	consoleTask, err := admin.ConsoleSend(c, api.SendRequest{To: "worker", Project: "team", Body: "human task"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := clients["worker"].Pull(c, 10, 0)
	if err != nil || len(got) != 2 {
		t.Fatalf("member delivery: %v count=%d", err, len(got))
	}
	if _, err := admin.RemoveProjectMember(c, "team", "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := clients["worker"].Progress(c, task.Message.ID, "working", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := clients["worker"].Ask(c, task.Message.ID, "which option?", nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := clients["lead"].Steer(c, task.Message.ID, "use option A", false); err != nil {
		t.Fatal(err)
	}
	reply, err := clients["worker"].Reply(c, task.Message.ID, "done", false)
	if err != nil || reply.Project != "team" || reply.To != "lead" {
		t.Fatalf("non-member reply: %v %+v", err, reply)
	}
	reply, err = clients["worker"].Reply(c, consoleTask.Message.ID, "done for human", false)
	if err != nil || !strings.HasPrefix(reply.To, "@console:") {
		t.Fatalf("console reply: %v %+v", err, reply)
	}
	got, err = clients["outsider"].Pull(c, 10, 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("rejected task reached outsider: %v count=%d", err, len(got))
	}
}
