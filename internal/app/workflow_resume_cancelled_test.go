package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

const resumeCancelledDef = `{"name":"resume-siblings","steps":[
 {"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"gate","agent":"gate","prompt":"gate"},
 {"id":"notes","agent":"notes","prompt":"notes {{input.frozen}} {{steps.gate.summary}}"},
 {"id":"finish","agent":"finisher","prompt":"finish"}],
 "edges":[{"from":"split","to":"gate"},
 {"from":"split","to":"notes","map":{"frozen":"inputs.subject"}},
 {"from":"gate","to":"finish"},{"from":"finish","to":"$end"},{"from":"notes","to":"$end"}]}`

func TestWorkflowRetryResumesRunEndedSiblingWithFrozenInput(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", map[string]any{"subject": "original"})
	e.reply("splitter", e.task("splitter"), "split", nil)
	oldNotes := e.task("notes")
	gate := e.task("gate")
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], gate.ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	before := e.run(run.ID)
	var frozen *domain.RunStep
	for _, st := range before.Steps {
		if st.StepID == "notes" {
			frozen = st
		}
	}
	if frozen == nil || frozen.CancelReason != domain.StepCancelRunEnded {
		t.Fatalf("missing provenance: %+v", frozen)
	}
	// A new definition must not change the cancelled task or its input.
	e.apply(strings.ReplaceAll(resumeCancelledDef, "notes {{input.frozen}} {{steps.gate.summary}}", "changed prompt"))
	r, report, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != domain.FlowRunning || strings.Join(report.Resumed, ",") != "notes" {
		t.Fatalf("retry: %+v %+v", r, report)
	}
	notes := e.task("notes")
	if notes.ID == oldNotes.ID || notes.Body != frozen.Input {
		t.Fatalf("frozen task changed: old=%q new=%q", frozen.Input, notes.Body)
	}
	e.reply("gate", e.task("gate"), "fixed", nil)
	e.reply("finisher", e.task("finisher"), "finished", nil)
	if got := e.run(run.ID).Run.Status; got != domain.FlowRunning {
		t.Fatalf("did not wait for notes: %s", got)
	}
	e.reply("notes", notes, "notes written", nil)
	done := e.run(run.ID)
	if done.Run.Status != domain.FlowSucceeded {
		t.Fatalf("not repaired: %+v", done.Run)
	}
	counts := map[string]int{}
	eventFound := false
	for _, st := range done.Steps {
		counts[st.StepID]++
	}
	for _, ev := range done.Events {
		if ev.Kind == domain.EvRetry && strings.Contains(ev.Text, "恢复因运行结束取消的步骤：notes") {
			eventFound = true
		}
	}
	if counts["split"] != 1 || counts["notes"] != 2 || counts["gate"] != 2 || counts["finish"] != 1 || !eventFound {
		t.Fatalf("unexpected replay/events: %v event=%v", counts, eventFound)
	}
}

func TestWorkflowRetryResumeCancelledSkipsManualAndUnknown(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "manual", true: "legacy"}[legacy], func(t *testing.T) {
			e := newWF(t, "splitter", "gate", "notes", "finisher")
			e.apply(resumeCancelledDef)
			run := e.start("resume-siblings", nil)
			e.reply("splitter", e.task("splitter"), "split", nil)
			if _, err := e.svc.Cancel(e.ctx, e.alice, run.ID); err != nil {
				t.Fatal(err)
			}
			if legacy {
				for _, st := range e.run(run.ID).Steps {
					if st.Status == domain.StepCancelled {
						st.CancelReason = ""
						if err := e.repo.SaveStep(e.ctx, st); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			_, report, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true})
			if err != nil {
				t.Fatal(err)
			}
			skipped := report.SkippedManual
			if legacy {
				skipped = report.SkippedUnknown
			}
			if len(report.Resumed) != 0 || strings.Join(skipped, ",") != "notes" {
				t.Fatalf("cancelled sibling resumed: %+v", report)
			}
			for _, st := range e.run(run.ID).Steps {
				if st.StepID == "notes" && st.Attempt != 1 {
					t.Fatal("notes restarted")
				}
			}
			e.reply("gate", e.task("gate"), "fixed", nil)
			e.reply("finisher", e.task("finisher"), "finished", nil)
			if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || !strings.Contains(got.Error, "notes") {
				t.Fatalf("skipped blocker lost: %+v", got)
			}
		})
	}
}

func TestWorkflowRetryResumeCancelledPreservesIndependentFailure(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	// Explicitly retry notes, leaving gate's independent failure intact.
	if _, _, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "notes", app.WorkflowRetryOptions{ResumeCancelled: true}); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "written", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || !strings.Contains(got.Error, "gate") {
		t.Fatalf("independent failure erased: %+v", got)
	}
}

func TestWorkflowRetryResumeCancelledKeepsHumanApprovalBinding(t *testing.T) {
	e := newWF(t, "splitter", "gate")
	e.apply(`{"name":"resume-approval","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"gate","agent":"gate","prompt":"gate"},{"id":"approve","human":"$starter","prompt":"approve frozen","options":["yes","no"]}],
 "edges":[{"from":"split","to":"gate"},{"from":"split","to":"approve"},{"from":"gate","to":"$end"},{"from":"approve","to":"$end"}]}`)
	run := e.start("resume-approval", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, _, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Decide(e.ctx, app.Caller{Name: "bob", MemberID: "mem_2"}, run.ID, "approve", "yes", ""); err == nil {
		t.Fatal("approval binding bypassed")
	}
	if _, err := e.svc.Decide(e.ctx, e.alice, run.ID, "approve", "yes", ""); err != nil {
		t.Fatal(err)
	}
	e.reply("gate", e.task("gate"), "fixed", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("approval not resumed: %+v", got)
	}
}

func TestWorkflowRetryResumeCancelledDoesNotAdoptPersonStoppedTask(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	notes := e.task("notes")
	if _, err := e.msgs.StopFromConsole(e.ctx, "alice", true, notes.ID, func(domain.AgentName) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Either polling order must preserve the person's stop. Equal timestamps
	// do not imply a stable order for independently saved step attempts.
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	_, report, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Resumed) != 0 {
		t.Fatalf("adopted manual stop: %+v", report)
	}
	for _, st := range e.run(run.ID).Steps {
		if st.StepID != "notes" {
			continue
		}
		if st.Attempt != 1 {
			t.Fatal("person-stopped task restarted")
		}
		// If notes was polled first it is already failed, not a cancelled
		// candidate. If gate ended the run first, provenance must be manual.
		if st.Status == domain.StepCancelled && st.CancelReason != domain.StepCancelManual {
			t.Fatalf("manual stop relabelled: %+v", st)
		}
	}
}

func TestWorkflowRetryResumeCancelledUsesLatestAttempt(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	// Attempt order must remain authoritative across a wall-clock adjustment.
	e.clock.t = e.clock.t.Add(-time.Second)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "notes"); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "completed", nil)
	_, report, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true})
	if err != nil || len(report.Resumed) != 0 {
		t.Fatalf("historical cancellation resurrected: %+v %v", report, err)
	}
	e.reply("gate", e.task("gate"), "fixed", nil)
	e.reply("finisher", e.task("finisher"), "finished", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("latest notes result lost: %+v", got)
	}
}

func TestWorkflowRetryResumeCancelledPreservesJoinArrivals(t *testing.T) {
	e := newWF(t, "splitter", "left", "gate", "notes", "joiner")
	e.apply(`{"name":"resume-join","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"left","agent":"left","prompt":"left"},{"id":"gate","agent":"gate","prompt":"gate"},
 {"id":"notes","agent":"notes","prompt":"notes"},{"id":"join","agent":"joiner","prompt":"{{input.left.text}} + {{input.gate.text}} + {{input.notes.text}}","join":"all"}],
 "edges":[{"from":"split","to":"left"},{"from":"split","to":"gate"},{"from":"split","to":"notes"},
 {"from":"left","to":"join"},{"from":"gate","to":"join"},{"from":"notes","to":"join"}]}`)
	run := e.start("resume-join", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	e.reply("left", e.task("left"), "left", map[string]any{"text": "first"})
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, _, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true}); err != nil {
		t.Fatal(err)
	}
	e.reply("gate", e.task("gate"), "gate", map[string]any{"text": "second"})
	e.reply("notes", e.task("notes"), "notes", map[string]any{"text": "third"})
	join := e.task("joiner")
	if !strings.Contains(join.Body, "first + second + third") {
		t.Fatalf("join inputs lost: %s", join.Body)
	}
	e.reply("joiner", join, "joined", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("join not repaired: %+v", got)
	}
}

func TestWorkflowRetryResumeCancelledKeepsUnstartedSiblingBlocked(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes", "finisher")
	e.apply(resumeCancelledDef)
	run := e.start("resume-siblings", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	if _, err := e.msgs.Fail(e.ctx, e.agents["gate"], e.task("gate").ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.reg.Remove(e.ctx, "gate", false); err != nil {
		t.Fatal(err)
	}
	// The requested step cannot dispatch, so the sibling is never restarted.
	r, report, err := e.svc.RetryWithOptions(e.ctx, e.alice, run.ID, "gate", app.WorkflowRetryOptions{ResumeCancelled: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != domain.FlowFailed || len(report.Resumed) != 0 || r.State.Blocked["notes"] == "" {
		t.Fatalf("unstarted sibling lost: %+v %+v", r, report)
	}
}
