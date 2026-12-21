package app_test

import (
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func TestWorkflowStepCancelRetryKeepsSiblingAndCompletedResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path, "splitter", "left", "right")
	e.apply(`{"name":"steps","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},{"id":"left","agent":"left","prompt":"left"},{"id":"right","agent":"right","prompt":"right"}],"edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},{"from":"left","to":"$end"},{"from":"right","to":"$end"}]}`)
	run := e.start("steps", nil)
	e.reply("splitter", e.task("splitter"), "retained result", map[string]any{"value": "keep"})
	left, right := e.task("left"), e.task("right")
	var old string
	for _, st := range e.run(run.ID).Steps {
		if st.StepID == "left" {
			old = st.ID
		}
	}
	other := app.Caller{Name: "bob", MemberID: "mem_bob"}
	if _, err := e.svc.CancelStep(e.ctx, other, run.ID, old); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("foreign cancellation: %v", err)
	}
	stopped, err := e.svc.CancelStep(e.ctx, e.alice, run.ID, old)
	if err != nil || stopped.Status != domain.FlowRunning {
		t.Fatalf("stopping one step stopped sibling: %+v %v", stopped, err)
	}
	m, _ := e.mr.Get(e.ctx, left.ID)
	sibling, _ := e.mr.Get(e.ctx, right.ID)
	if !m.Status.Terminal() || sibling.Status.Terminal() {
		t.Fatal("wrong tasks stopped")
	}
	e = e.restart(path)
	e.svc.Tick(e.ctx)
	if _, err := e.svc.RetryStep(e.ctx, e.alice, run.ID, old); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelStep(e.ctx, e.alice, run.ID, old); !domain.IsCode(err, domain.CodeInvalidState) {
		t.Fatalf("stale attempt stopped current work: %v", err)
	}
	if _, err := e.svc.RetryStep(e.ctx, e.alice, run.ID, "split"); !domain.IsCode(err, domain.CodeInvalidState) {
		t.Fatalf("completed step was retried: %v", err)
	}
	if e.taskCount(run.ID) != 4 {
		t.Fatal("retry duplicated a sibling or completed step")
	}
	for _, st := range e.run(run.ID).Steps {
		if st.StepID == "split" && (st.Attempt != 1 || st.Summary != "retained result" || st.Output["value"] != "keep") {
			t.Fatal("completed result was changed")
		}
	}
	e.reply("right", right, "right", nil)
	e.reply("left", e.task("left"), "left", nil)
	if e.run(run.ID).Run.Status != domain.FlowSucceeded {
		t.Fatal("run did not recover from its step stop")
	}
}

func TestWorkflowHumanStepRestartAndCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path)
	e.apply(`{"name":"human-recover","steps":[{"id":"approve","human":"$starter","prompt":"approve?","options":["yes","no"]}],"edges":[{"from":"approve","to":"$end"}]}`)
	run := e.start("human-recover", nil)
	id := e.run(run.ID).Steps[0].ID
	e = e.restart(path)
	e.svc.Tick(e.ctx)
	if len(e.run(run.ID).Steps) != 1 || e.run(run.ID).Steps[0].ID != id {
		t.Fatal("restart replaced the pending decision")
	}
	if _, err := e.svc.CancelStep(e.ctx, e.alice, run.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Decide(e.ctx, e.alice, run.ID, "approve", "yes", "late"); !domain.IsCode(err, domain.CodeInvalidState) {
		t.Fatalf("cancelled decision accepted a late answer: %v", err)
	}
	if _, err := e.svc.RetryStep(e.ctx, e.alice, run.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Decide(e.ctx, e.alice, run.ID, "approve", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if e.run(run.ID).Run.Status != domain.FlowSucceeded {
		t.Fatal("decision did not complete")
	}
}

func TestWorkflowDefaultRetryChoosesFailureNotCancelledSibling(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.task("gate")
	e.noTask("notes")
	if e.taskCount(run.ID) != 4 {
		t.Fatal("default retry replaced completed work")
	}
}

func TestWorkflowFanoutRoleSelectionCountsPendingDispatches(t *testing.T) {
	e := newWF(t, "splitter")
	for _, name := range []string{"review-a", "review-b"} {
		r, err := e.reg.Register(e.ctx, app.RegisterInput{Name: name, Labels: []string{"role=review"}, Binding: domain.Binding{Harness: "claude", SessionID: name + "-session"}})
		if err != nil {
			t.Fatal(err)
		}
		e.agents[name] = r.Agent
	}
	e.apply(`{"name":"roles","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},{"id":"a","role":"review","prompt":"first"},{"id":"b","role":"review","prompt":"second"}],"edges":[{"from":"split","to":"a"},{"from":"split","to":"b"}]}`)
	r := e.start("roles", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	steps := e.run(r.ID).Steps
	var targets []string
	for _, st := range steps {
		if st.StepID != "split" {
			targets = append(targets, st.Target)
		}
	}
	if len(targets) != 2 || targets[0] == targets[1] {
		t.Fatalf("pending tasks did not count towards role load: %v", targets)
	}
}
