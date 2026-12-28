package integration_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestTaskWaitingRealHubQuestionApprovalSecretAndCLI(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	for _, project := range []string{"acme", "other"} {
		if _, err := x.owner.CreateProject(c, api.CreateProjectRequest{Name: project}); err != nil {
			t.Fatal(err)
		}
		if _, err := x.owner.PutProjectMember(c, project, "worker", api.ProjectMemberRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	sent, err := x.owner.ConsoleSend(c, api.SendRequest{To: "worker", Body: "original task body must not be projected", Project: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.agent.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err = x.agent.Ack(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	question, _, err := x.agent.Ask(c, sent.Message.ID, "Choose A or B?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// Ask notifications are already closed for a person. The task's asking ID is authoritative.
	if question.Status != "done" {
		t.Fatal("fixture question not closed", question)
	}
	out, err := x.owner.TaskWaiting(c, "acme", "", 0)
	if err != nil || len(out.Items) != 1 {
		t.Fatalf("question: %+v %v", out, err)
	}
	q := out.Items[0]
	if q.Kind != "question" || q.TaskID != sent.Message.ID || q.QuestionID != question.ID || q.Summary != "Choose A or B?" || q.WaitingFor != "@console:owner" || q.Agent.Binding.SessionID != "s1" {
		t.Fatalf("question DTO: %+v", q)
	}

	x.agent.ApprovalTask = sent.Message.ID
	sec, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "DEMO", Reason: "for the task", Commands: []string{"gh"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(x.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ar := sqlite.NewApprovalRepo(db)
	ap, err := ar.Get(c, sec.ApprovalID)
	if err != nil || ap.TaskID != sent.Message.ID {
		t.Fatalf("task provenance %+v %v", ap, err)
	}
	// A status save must preserve immutable task provenance.
	if err = ar.Save(c, ap); err != nil {
		t.Fatal(err)
	}
	base := *ap
	base.ID = "apr_generic"
	base.Kind = "action_grant"
	base.What = "Approve a computer action"
	base.Payload = `{"private":"must-not-project"}`
	base.Body = []byte("must-not-project")
	base.CreatedAt = base.CreatedAt.Add(time.Second)
	if err = ar.Create(c, &base); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		id, status, task string
		at               time.Time
	}{
		{"apr_unbound", "pending", "", time.Now()},
		{"apr_expired", "pending", sent.Message.ID, time.Now().Add(-25 * time.Hour)},
		{"apr_decided", "denied", sent.Message.ID, time.Now()},
	} {
		a := base
		a.ID = v.id
		a.TaskID = v.task
		a.Status = v.status
		a.CreatedAt = v.at
		if err = ar.Create(c, &a); err != nil {
			t.Fatal(err)
		}
	}
	out, err = x.owner.TaskWaiting(c, "acme", "", 0)
	if err != nil || len(out.Items) != 3 {
		t.Fatalf("all waits: %+v %v", out, err)
	}
	found := map[string]bool{}
	for _, v := range out.Items {
		found[v.Kind] = true
		if v.TaskID != sent.Message.ID || v.Project != "acme" || v.Agent.Name != "worker" {
			t.Fatalf("bad task link: %+v", v)
		}
		if v.Kind == "secret" && (v.SecretID != sec.ID || v.ApprovalID != sec.ApprovalID) {
			t.Fatalf("bad secret IDs: %+v", v)
		}
	}
	if !found["question"] || !found["secret"] || !found["approval"] {
		t.Fatal(found)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "must-not-project") || strings.Contains(string(raw), "original task body") {
		t.Fatalf("private request projected: %s", raw)
	}
	small, err := x.owner.TaskWaiting(c, "acme", "", 1)
	if err != nil || !small.Truncated || len(small.Items) != 1 || small.Items[0].ID != out.Items[0].ID {
		t.Fatalf("limit/order: %+v %v", small, err)
	}
	empty, err := x.owner.TaskWaiting(c, "other", "", 0)
	if err != nil || len(empty.Items) != 0 || empty.Items == nil {
		t.Fatalf("project isolation: %+v %v", empty, err)
	}
	if _, err = x.owner.TaskWaiting(c, "", "", 0); err == nil {
		t.Fatal("unscoped query accepted")
	}
	if _, err = x.owner.TaskWaiting(c, "acme", "", 501); err == nil {
		t.Fatal("oversized query accepted")
	}

	// Agent inspection uses its own scope, even when requesting its owner's waits.
	mine, err := x.agent.TaskWaiting(c, "acme", "@console:owner", 0)
	if err != nil || len(mine.Items) != 3 {
		t.Fatalf("own work: %+v %v", mine, err)
	}
	token := x.register(api.RegisterRequest{Name: "sibling"})
	if _, err = x.owner.PutProjectMember(c, "acme", "sibling", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	sibling := x.client(token)
	mine, err = sibling.TaskWaiting(c, "acme", "@console:owner", 0)
	if err != nil || len(mine.Items) != 0 {
		t.Fatalf("sibling read private work: %+v %v", mine, err)
	}
	cli := newCLI(t, x.hub, filepath.Join(t.TempDir(), "cli.yaml"))
	cli.env["MYCO_TOKEN"] = token
	delete(cli.env, "MYCO_ADMIN_TOKEN")
	cli.env["HOME"] = t.TempDir()
	code, stdout, stderr := cli.run(c, "task", "waiting", "--project", "acme", "--for", "@console:owner")
	if code != 0 || !json.Valid([]byte(stdout)) || !strings.Contains(stdout, `"items": []`) {
		t.Fatalf("CLI waiting: %d %s %s", code, stdout, stderr)
	}

	if _, err = x.owner.ConsoleSteer(c, sent.Message.ID, "A"); err != nil {
		t.Fatal(err)
	}
	out, err = x.owner.TaskWaiting(c, "acme", "", 0)
	if err != nil || len(out.Items) != 2 {
		t.Fatalf("answered question remained: %+v %v", out, err)
	}
	if _, err = x.owner.DecideApproval(c, "apr_generic", false); err != nil {
		t.Fatal(err)
	}
	if _, err = x.owner.DecideApproval(c, sec.ApprovalID, false); err != nil {
		t.Fatal(err)
	}
	out, err = x.owner.TaskWaiting(c, "acme", "", 0)
	if err != nil || len(out.Items) != 0 {
		t.Fatalf("decided approvals remained: %+v %v", out, err)
	}
	// A closed task may still be read through the normal message API.
	if _, err = x.agent.Reply(c, sent.Message.ID, "finished", false); err != nil {
		t.Fatal(err)
	}
	if _, err = x.agent.GetMessage(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalTaskProvenanceRejectsOtherAgentsAndClosedTasks(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	other := x.register(api.RegisterRequest{Name: "other"})
	_ = other
	foreign, err := x.owner.ConsoleSend(c, api.SendRequest{To: "other", Body: "other work"})
	if err != nil {
		t.Fatal(err)
	}
	x.agent.ApprovalTask = foreign.Message.ID
	if _, err = x.agent.RequestSecret(c, api.SecretRequest{Name: "FOREIGN", Reason: "for task", Commands: []string{"gh"}}, false, false); err == nil {
		t.Fatal("foreign task provenance accepted")
	}
	mine, err := x.owner.ConsoleSend(c, api.SendRequest{To: "worker", Body: "my work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.agent.Transition(c, mine.Message.ID, "done", false); err != nil {
		t.Fatal(err)
	}
	x.agent.ApprovalTask = mine.Message.ID
	if _, err = x.agent.RequestSecret(c, api.SecretRequest{Name: "CLOSED", Reason: "for task", Commands: []string{"gh"}}, false, false); err == nil {
		t.Fatal("closed task provenance accepted")
	}
	// Existing clients can continue to request an unbound secret.
	x.agent.ApprovalTask = ""
	if _, err = x.agent.RequestSecret(c, api.SecretRequest{Name: "LEGACY", Reason: "outside a task", Commands: []string{"gh"}}, false, false); err != nil {
		t.Fatal(err)
	}
	list, err := x.owner.Approvals(c, "pending")
	if err != nil || len(list) != 1 {
		t.Fatalf("invalid provenance created approval: %+v %v", list, err)
	}
	db, err := sqlite.Open(x.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ap, err := sqlite.NewApprovalRepo(db).Get(c, list[0].ID)
	if err != nil || ap.TaskID != "" {
		t.Fatalf("legacy approval: %+v %v", ap, err)
	}
	if ap.Status != domain.ApprovalPending {
		t.Fatal(ap.Status)
	}
}

func TestTaskWaitingMemberAndProjectIsolation(t *testing.T) {
	c := ctx(t)
	x := newChatHub(t)
	if _, err := x.bob.SetVisibility(c, "bob-claude", "team"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.owner.CreateProject(c, api.CreateProjectRequest{Name: "shared", Visibility: "team"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bob-claude", "carol-coord"} {
		if _, err := x.owner.PutProjectMember(c, "shared", name, api.ProjectMemberRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(sender interface {
		ConsoleSend(context.Context, api.SendRequest) (*api.SendResponse, error)
	}, body string) string {
		task, err := sender.ConsoleSend(c, api.SendRequest{To: "bob-claude", Body: "work", Project: "shared"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = x.bot.Pull(c, 10, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, err = x.bot.Ask(c, task.Message.ID, body, nil, false); err != nil {
			t.Fatal(err)
		}
		return task.Message.ID
	}
	bobTask := ask(x.bob, "Bob's question")
	carolTask := ask(x.carol, "Carol's private question")
	got, err := x.bob.TaskWaiting(c, "shared", "", 0)
	if err != nil || len(got.Items) != 1 || got.Items[0].TaskID != bobTask {
		t.Fatalf("bob isolation: %+v %v", got, err)
	}
	if _, err = x.bob.TaskWaiting(c, "shared", "@console:carol", 0); err == nil {
		t.Fatal("member read another person's waits")
	}
	got, err = x.carol.TaskWaiting(c, "shared", "", 0)
	if err != nil || len(got.Items) != 1 || got.Items[0].TaskID != carolTask || got.Items[0].Agent.Binding.SessionID != "" {
		t.Fatalf("session privacy: %+v %v", got, err)
	}
	got, err = x.owner.TaskWaiting(c, "shared", "@console:carol", 0)
	if err != nil || len(got.Items) != 1 || got.Items[0].Agent.Binding.SessionID != "bob-claude" {
		t.Fatalf("owner view: %+v %v", got, err)
	}
	if _, err = x.coord.TaskWaiting(c, "shared", "@console:bob", 0); err == nil {
		t.Fatal("agent borrowed another member's view")
	}
	if _, err := x.owner.CreateProject(c, api.CreateProjectRequest{Name: "private"}); err != nil {
		t.Fatal(err)
	}
	if _, err = x.bob.TaskWaiting(c, "private", "", 0); err == nil {
		t.Fatal("private project exposed")
	}
	// A question may be sealed even while its notification is already done.
	db, err := sqlite.Open(x.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewMessageRepo(db)
	task, err := repo.Get(c, bobTask)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(c, `UPDATE messages SET body=? WHERE id=?`, domain.SealedPrefix+"fixture-ciphertext-not-for-projection", task.Asking); err != nil {
		t.Fatal(err)
	}
	got, err = x.bob.TaskWaiting(c, "shared", "", 0)
	if err != nil || len(got.Items) != 1 || !got.Items[0].Encrypted || got.Items[0].Summary != "(encrypted)" {
		t.Fatalf("sealed summary: %+v %v", got, err)
	}
}

func TestSecretCLIRecordsRunnerTaskProvenance(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	// The CLI uses the current runner task only, not the most recent task on an agent.
	token := x.register(api.RegisterRequest{Name: "cli-worker"})
	task, err := x.owner.ConsoleSend(c, api.SendRequest{To: "cli-worker", Body: "CLI work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.owner.ConsoleSend(c, api.SendRequest{To: "cli-worker", Body: "newer task must not steal provenance"}); err != nil {
		t.Fatal(err)
	}
	cli := newCLI(t, x.hub, filepath.Join(t.TempDir(), "cli.yaml"))
	cli.env["MYCO_TOKEN"] = token
	delete(cli.env, "MYCO_ADMIN_TOKEN")
	cli.env["HOME"] = t.TempDir()
	cli.env["MYCO_MESSAGE_ID"] = task.Message.ID
	cli.env["MYCO_MESSAGE_TYPE"] = "task"
	cli.must(c, "secret", "request", "CLI_DEMO", "--for-command", "gh", "--reason", "for the current task")
	db, err := sqlite.Open(x.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	approvals, err := sqlite.NewApprovalRepo(db).ListByAgent(c, "cli-worker", 10)
	if err != nil || len(approvals) != 1 || approvals[0].TaskID != task.Message.ID {
		t.Fatalf("CLI task association: %+v %v", approvals, err)
	}
	// A note has message provenance, but must never be treated as a task approval.
	note, err := x.owner.ConsoleSend(c, api.SendRequest{To: "cli-worker", Body: "FYI", Type: "note"})
	if err != nil {
		t.Fatal(err)
	}
	cli.env["MYCO_MESSAGE_ID"] = note.Message.ID
	cli.env["MYCO_MESSAGE_TYPE"] = "note"
	cli.must(c, "secret", "request", "NOTE_DEMO", "--for-command", "gh", "--reason", "outside task")
	approvals, err = sqlite.NewApprovalRepo(db).ListByAgent(c, "cli-worker", 10)
	if err != nil || len(approvals) != 2 {
		t.Fatalf("note request %+v %v", approvals, err)
	}
	for _, ap := range approvals {
		if strings.Contains(ap.What, "NOTE_DEMO") && ap.TaskID != "" {
			t.Fatalf("note was bound as task: %+v", ap)
		}
	}
}
