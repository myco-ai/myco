package app_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

const sharedFailureDef = `{"name":"shared-failure","steps":[
 {"id":"entry","agent":"entry","prompt":"entry"},
 {"id":"a","agent":"a","prompt":"a"},{"id":"b","agent":"b","prompt":"b"},
 {"id":"h","agent":"handler","prompt":"report failure"}],
 "edges":[{"from":"entry","to":"a"},{"from":"a","to":"b"},{"from":"a","to":"h","onError":true},
 {"from":"b","to":"$end"},{"from":"b","to":"h","onError":true},{"from":"h","to":"$fail"}]}`

func failWorkflowTask(e *wfEnv, agent string) {
	e.t.Helper()
	if _, err := e.msgs.Fail(e.ctx, e.agents[agent], e.task(agent).ID, "broken", false); err != nil {
		e.t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
}

func sharedFailureRun(t *testing.T) (*wfEnv, *domain.WorkflowRun) {
	t.Helper()
	e := newWF(t, "entry", "a", "b", "handler")
	e.apply(sharedFailureDef)
	run := e.start("shared-failure", nil)
	e.reply("entry", e.task("entry"), "started", nil)
	return e, run
}

func TestWorkflowRetryClearsSharedHandlerCause(t *testing.T) {
	e, run := sharedFailureRun(t)
	e.reply("a", e.task("a"), "a completed", nil)
	failWorkflowTask(e, "b")
	e.reply("handler", e.task("handler"), "failure reported", nil)
	before := e.run(run.ID).Run
	if before.Status != domain.FlowFailed || len(before.State.BlockCauses["h"]) != 1 {
		t.Fatalf("missing cause: %+v", before)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
		t.Fatal(err)
	}
	e.reply("b", e.task("b"), "b repaired", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded || len(got.State.Blocked) != 0 {
		t.Fatalf("shared handler still blocked repaired branch: %+v", got)
	}
}

func TestWorkflowRetryKeepsIndependentSharedHandlerCause(t *testing.T) {
	e, run := sharedFailureRun(t)
	failWorkflowTask(e, "a")
	e.reply("handler", e.task("handler"), "a failed", nil)
	// An explicit b retry does not repair the earlier a failure, even though
	// both failures use the same handler and that handler executes again.
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
		t.Fatal(err)
	}
	failWorkflowTask(e, "b")
	e.reply("handler", e.task("handler"), "b failed too", nil)
	if facts := e.run(run.ID).Run.State.BlockCauses["h"]; len(facts) != 2 {
		t.Fatalf("independent cause overwritten: %+v", facts)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
		t.Fatal(err)
	}
	e.reply("b", e.task("b"), "b repaired", nil)
	got := e.run(run.ID).Run
	if got.Status != domain.FlowFailed || got.State.Blocked["h"] == "" || len(got.State.BlockCauses["h"]) != 1 {
		t.Fatalf("a failure erased by b retry: %+v", got)
	}
	foundA := false
	for _, ref := range got.State.BlockCauses["h"][0].Path {
		if ref.Step == "a" && ref.Attempt == 1 {
			foundA = true
		}
	}
	if !foundA {
		t.Fatalf("remaining cause is not a: %+v", got.State.BlockCauses)
	}
}

func TestWorkflowRetrySharedHandlerBlocksAgainOnNewFailure(t *testing.T) {
	e, run := sharedFailureRun(t)
	e.reply("a", e.task("a"), "a completed", nil)
	for attempt := 1; attempt <= 2; attempt++ {
		failWorkflowTask(e, "b")
		e.reply("handler", e.task("handler"), "failure reported", nil)
		got := e.run(run.ID).Run
		if got.Status != domain.FlowFailed || len(got.State.BlockCauses["h"]) != 1 {
			t.Fatalf("attempt %d did not block: %+v", attempt, got)
		}
		found := false
		for _, ref := range got.State.BlockCauses["h"][0].Path {
			if ref.Step == "b" && ref.Attempt == attempt {
				found = true
			}
		}
		if !found {
			t.Fatalf("wrong failing attempt: %+v", got.State.BlockCauses)
		}
		if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
			t.Fatal(err)
		}
	}
	e.reply("b", e.task("b"), "finally repaired", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("repeated handler cause retained: %+v", got)
	}
}

func TestWorkflowRetryKeepsLegacySharedHandlerBlock(t *testing.T) {
	e, run := sharedFailureRun(t)
	e.reply("a", e.task("a"), "a completed", nil)
	failWorkflowTask(e, "b")
	e.reply("handler", e.task("handler"), "failure reported", nil)
	old := e.run(run.ID).Run
	old.State.BlockCauses = nil
	old.State.StepParents = nil
	old.State.JoinParents = nil
	if err := e.repo.SaveRun(e.ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
		t.Fatal(err)
	}
	e.reply("b", e.task("b"), "b repaired", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || got.State.Blocked["h"] == "" {
		t.Fatalf("legacy failure guessed away: %+v", got)
	}
}

func TestWorkflowRetryClearsSharedHandlerChainCause(t *testing.T) {
	e := newWF(t, "entry", "a", "b", "handler", "reporter")
	def := strings.Replace(sharedFailureDef, `{"id":"h","agent":"handler","prompt":"report failure"}`, `{"id":"h","agent":"handler","prompt":"report failure"},{"id":"report","agent":"reporter","prompt":"report"}`, 1)
	def = strings.Replace(def, `{"from":"h","to":"$fail"}`, `{"from":"h","to":"report"},{"from":"report","to":"$fail"}`, 1)
	e.apply(def)
	run := e.start("shared-failure", nil)
	e.reply("entry", e.task("entry"), "started", nil)
	e.reply("a", e.task("a"), "a completed", nil)
	failWorkflowTask(e, "b")
	e.reply("handler", e.task("handler"), "handled", nil)
	e.reply("reporter", e.task("reporter"), "reported", nil)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "b"); err != nil {
		t.Fatal(err)
	}
	e.reply("b", e.task("b"), "b repaired", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("transitive cause retained: %+v", got)
	}
}
