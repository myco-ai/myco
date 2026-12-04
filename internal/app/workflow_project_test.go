package app_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func (e *wfEnv) project(names ...string) {
	e.t.Helper()
	p := &domain.Project{ID: "prj_workflow", Name: "team", Visibility: "team", CreatedAt: e.clock.t, UpdatedAt: e.clock.t}
	if err := e.projects.Create(e.ctx, p); err != nil {
		e.t.Fatal(err)
	}
	for _, name := range names {
		if err := e.projects.PutMember(e.ctx, &domain.ProjectMember{Project: p.ID, Agent: domain.AgentName(name), AddedAt: e.clock.t}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func TestWorkflowProjectCheckAndApply(t *testing.T) {
	e := newWF(t, "member", "outsider", "box-build")
	e.project("member")
	if _, err := e.reg.SetAlias(e.ctx, "reviewer", "outsider", false); err != nil {
		t.Fatal(err)
	}
	def := &domain.WorkflowDef{Name: "project-flow", Project: "team", Steps: []domain.StepDef{
		{ID: "write", Agent: "member", Prompt: "write"},
		{ID: "review", Agent: "reviewer", Prompt: "review"},
		{ID: "build", Computer: "box-build", Run: "echo ok"},
		{ID: "future", Agent: "future-agent", Prompt: "later"},
	}}
	chk := e.svc.Check(e.ctx, def)
	text := strings.Join(chk.Problems, ";")
	for _, want := range []string{"step review: outsider", "step build: box-build", "step future: future-agent", "myco project add --name team --agent outsider", "myco project add --name team --agent box-build", "myco project add --name team --agent future-agent"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in check: %+v", want, chk)
		}
	}
	for _, dry := range []bool{true, false} {
		_, err := e.svc.Apply(e.ctx, e.alice, def, dry)
		if !domain.IsCode(err, domain.CodePermissionDenied) {
			t.Fatalf("dry=%t: %v", dry, err)
		}
	}
	if n, err := e.repo.Count(e.ctx); err != nil || n != 0 {
		t.Fatalf("invalid workflow saved: %d %v", n, err)
	}
	// A human approval is not a task recipient; dynamic targets are checked on send.
	e.apply(`{"name":"dynamic","project":"team","steps":[{"id":"one","agent":"{{inputs.agent}}","prompt":"p"},{"id":"two","computer":"{{inputs.computer}}","run":"echo ok"},{"id":"approve","human":"bob","prompt":"ok?","options":["yes","no"]}]}`)
	def.Project = ""
	if chk := e.svc.Check(e.ctx, def); len(chk.Problems) != 0 {
		t.Fatalf("projectless workflow: %+v", chk)
	}
	// Computer members work too; no machine/spawn exception is needed.
	if err := e.projects.PutMember(e.ctx, &domain.ProjectMember{Project: "prj_workflow", Agent: "box-build", AddedAt: e.clock.t}); err != nil {
		t.Fatal(err)
	}
	e.apply(`{"name":"computer","project":"team","steps":[{"id":"build","computer":"box-build","run":"echo ok"}]}`)
	run := e.start("computer", nil)
	if m := e.task("box-build"); m.Project != "team" || m.Workflow != run.ID {
		t.Fatalf("computer task: %+v", m)
	}
}

func TestWorkflowProjectStartPreflightAndAutomation(t *testing.T) {
	e := newWF(t, "first", "later")
	e.project("first", "later")
	e.apply(`{"name":"flow","project":"team","steps":[{"id":"one","agent":"first","prompt":"p"},{"id":"two","agent":"later","prompt":"p"}]}`)
	name, wf := "scheduled", "flow"
	on := true
	automation, err := e.aut.Create(e.ctx, e.alice, app.AutomationInput{Name: &name, Workflow: &wf, Webhook: &on})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.projects.DeleteMember(e.ctx, "prj_workflow", "later"); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		_, _, err := e.svc.Start(e.ctx, e.alice, "flow", app.StartInput{DryRun: dry})
		if !domain.IsCode(err, domain.CodePermissionDenied) || !strings.Contains(err.Error(), "step two: later") {
			t.Fatalf("dry=%t: %v", dry, err)
		}
	}
	ar, err := e.aut.Webhook(e.ctx, automation.Automation.ID, automation.Secret, &domain.WebhookRequest{Body: `{}`})
	if err != nil || ar.Outcome != domain.RunFailed || !strings.Contains(ar.Error, "later is not a member") {
		t.Fatalf("automation: %+v %v", ar, err)
	}
	if runs, err := e.repo.ListRuns(e.ctx, domain.RunFilter{}); err != nil || len(runs) != 0 {
		t.Fatalf("run created before preflight: %v %v", runs, err)
	}
	e.noTask("first")
}

func TestWorkflowProjectRoleNeverSelectsOutsiders(t *testing.T) {
	e := newWF(t, "member", "outsider")
	e.project("member")
	for _, name := range []domain.AgentName{"member", "outsider"} {
		if _, err := e.reg.Bind(e.ctx, e.agents[string(name)], domain.Binding{Harness: "claude", SessionID: string(name) + "-s"}); err != nil {
			t.Fatal(err)
		}
		description := "reviewer"
		if _, err := e.reg.UpdateProfile(e.ctx, string(name), nil, &description, nil, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	e.apply(`{"name":"role","project":"team","steps":[{"id":"review","role":"reviewer","prompt":"p"}]}`)
	// The member is busy; even an idle matching outsider cannot be chosen.
	if _, err := e.msgs.SendFromMember(e.ctx, "alice", "mem_1", app.SendInput{To: "member", Body: "busy"}); err != nil {
		t.Fatal(err)
	}
	e.task("member")
	run := e.start("role", nil)
	e.task("member")
	e.noTask("outsider")
	if _, err := e.svc.Cancel(e.ctx, e.alice, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.projects.DeleteMember(e.ctx, "prj_workflow", "member"); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.svc.Start(e.ctx, e.alice, "role", app.StartInput{DryRun: true})
	if !domain.IsCode(err, domain.CodeNotFound) || !strings.Contains(err.(*domain.Error).Suggestion, "myco project add --name team --agent") {
		t.Fatalf("role fell back outside project: %v", err)
	}
	e.noTask("outsider")
}

func TestWorkflowProjectRetryChecksOnlyRestartedStep(t *testing.T) {
	e := newWF(t, "first", "later")
	e.project("first", "later")
	e.apply(`{"name":"retry","project":"team","steps":[{"id":"one","agent":"first","prompt":"p"},{"id":"two","agent":"later","prompt":"p"}]}`)
	run := e.start("retry", nil)
	e.reply("first", e.task("first"), "done", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["later"], e.task("later").ID, "fail", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if err := e.projects.DeleteMember(e.ctx, "prj_workflow", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "two"); err != nil {
		t.Fatalf("unrelated removal blocked retry: %v", err)
	}
	e.task("later")
	if _, err := e.svc.Cancel(e.ctx, e.alice, run.ID); err != nil {
		t.Fatal(err)
	}
	before := e.run(run.ID)
	if err := e.projects.DeleteMember(e.ctx, "prj_workflow", "later"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "two"); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("removed retry target: %v", err)
	}
	after := e.run(run.ID)
	if after.Run.Status != before.Run.Status || len(after.Steps) != len(before.Steps) || len(after.Events) != len(before.Events) {
		t.Fatal("rejected retry changed the run")
	}
	e.noTask("later")
}

func TestWorkflowProjectResumeChecksFrozenRecipient(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.project("splitter", "gate", "notes", "finisher")
	e.apply(strings.Replace(resumeCancelledDef, `"name":"resume-siblings"`, `"name":"resume-siblings","project":"team"`, 1))
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	e.task("notes")
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "fail", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if err := e.projects.DeleteMember(e.ctx, "prj_workflow", "notes"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true}); !domain.IsCode(err, domain.CodePermissionDenied) || !strings.Contains(err.Error(), "step notes: notes") {
		t.Fatalf("resume removed target: %v", err)
	}
	e.noTask("gate")
	// Without sibling resume, its membership is irrelevant to this retry.
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "gate"); err != nil {
		t.Fatal(err)
	}
	e.task("gate")
}
