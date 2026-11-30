package app_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestWorkflowBranchRetryPreservesBlockingFailure(t *testing.T) {
	e := newWF(t, "splitter", "verifier", "reviewer", "updater", "finisher")
	e.apply(`{"name":"retry-branches","steps":[
 {"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"verify","agent":"verifier","prompt":"verify"},
 {"id":"review","agent":"reviewer","prompt":"review"},
 {"id":"update","agent":"updater","prompt":"update"},
 {"id":"finish","agent":"finisher","prompt":"finish"}],
 "edges":[{"from":"split","to":"verify"},{"from":"split","to":"review"},
 {"from":"verify","to":"finish"},{"from":"finish","to":"$end"},
 {"from":"review","to":"update"},{"from":"review","to":"$end","onError":true},
 {"from":"update","to":"$end"},{"from":"update","to":"$end","onError":true}]}`)
	run := e.start("retry-branches", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	required := e.task("verifier")
	if _, err := e.msgs.Fail(e.ctx, e.agents["verifier"], required.ID, "verification failed", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed {
		t.Fatalf("initial failure: %+v", got)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "review"); err != nil {
		t.Fatal(err)
	}
	e.reply("reviewer", e.task("reviewer"), "reviewed", nil)
	e.reply("updater", e.task("updater"), "updated", nil)
	got := e.run(run.ID)
	if got.Run.Status != domain.FlowFailed || !strings.Contains(got.Run.Error, "verify") {
		t.Fatalf("unrelated retry erased blocking failure: status=%s error=%q", got.Run.Status, got.Run.Error)
	}
	for _, st := range got.Steps {
		if st.StepID == "finish" {
			t.Fatal("required successor ran without verification")
		}
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "verify"); err != nil {
		t.Fatal(err)
	}
	e.reply("verifier", e.task("verifier"), "verified", nil)
	e.reply("finisher", e.task("finisher"), "finished", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded || got.Error != "" {
		t.Fatalf("required branch repaired: %+v", got)
	}
}

func TestWorkflowRetryKeepsPartialJoinArrivals(t *testing.T) {
	e := newWF(t, "splitter", "left", "right", "joiner")
	e.apply(`{"name":"retry-join","steps":[
 {"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"left","agent":"left","prompt":"left"},{"id":"right","agent":"right","prompt":"right"},
 {"id":"join","agent":"joiner","prompt":"{{input.left.text}} + {{input.right.text}}","join":"all"}],
 "edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},{"from":"left","to":"join"},{"from":"right","to":"join"}]}`)
	run := e.start("retry-join", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	e.reply("left", e.task("left"), "left", map[string]any{"text": "first"})
	m := e.task("right")
	if _, err := e.msgs.Fail(e.ctx, e.agents["right"], m.ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "right"); err != nil {
		t.Fatal(err)
	}
	e.reply("right", e.task("right"), "right", map[string]any{"text": "second"})
	join := e.task("joiner")
	if !strings.Contains(join.Body, "first + second") {
		t.Fatalf("lost join input: %s", join.Body)
	}
	e.reply("joiner", join, "joined", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("repaired join: %+v", got)
	}
}

func TestWorkflowRetryReselectsExclusiveBranch(t *testing.T) {
	e := newWF(t, "chooser", "left", "right")
	e.apply(`{"name":"retry-exclusive","steps":[{"id":"choose","agent":"chooser","prompt":"choose"},
 {"id":"left","agent":"left","prompt":"left"},{"id":"right","agent":"right","prompt":"right"}],
 "edges":[{"from":"choose","to":"left","when":"output.left"},{"from":"choose","to":"right","when":"!output.left"}]}`)
	run := e.start("retry-exclusive", nil)
	e.reply("chooser", e.task("chooser"), "left", map[string]any{"left": true})
	m := e.task("left")
	if _, err := e.msgs.Fail(e.ctx, e.agents["left"], m.ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "choose"); err != nil {
		t.Fatal(err)
	}
	e.reply("chooser", e.task("chooser"), "right", map[string]any{"left": false})
	e.reply("right", e.task("right"), "done", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("unselected branch was required: %+v", got)
	}
	// Empty ledgers survive storage; old snapshots can also reconstruct an
	// ancestor retry that legitimately selected a different exclusive branch.
	for _, legacy := range []bool{false, true} {
		if legacy {
			r := e.run(run.ID).Run
			r.State.StatusTracked = false
			r.State.Blocked = nil
			if err := e.repo.SaveRun(e.ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "right"); err != nil {
			t.Fatal(err)
		}
		e.reply("right", e.task("right"), "done again", nil)
		if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
			t.Fatalf("historical failed attempt became blocking (legacy=%v): %+v", legacy, got)
		}
	}

}

func TestWorkflowNonBlockingErrorRemainsNonBlockingAfterRetry(t *testing.T) {
	e := newWF(t, "splitter", "required", "optional")
	e.apply(`{"name":"retry-optional","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"required","agent":"required","prompt":"required"},{"id":"optional","agent":"optional","prompt":"optional"}],
 "edges":[{"from":"split","to":"required"},{"from":"split","to":"optional"},
 {"from":"required","to":"$end"},{"from":"optional","to":"$end"},{"from":"optional","to":"$end","onError":true}]}`)
	run := e.start("retry-optional", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	m := e.task("optional")
	if _, err := e.msgs.Fail(e.ctx, e.agents["optional"], m.ID, "notes unavailable", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	e.reply("required", e.task("required"), "done", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("handled failure blocked: %+v", got)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "optional"); err != nil {
		t.Fatal(err)
	}
	m = e.task("optional")
	if _, err := e.msgs.Fail(e.ctx, e.agents["optional"], m.ID, "still unavailable", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("retried handled failure blocked: %+v", got)
	}
}

func TestWorkflowRetryKeepsCancelledSiblingIncomplete(t *testing.T) {
	e := newWF(t, "splitter", "left", "right")
	e.apply(`{"name":"retry-cancelled","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"left","agent":"left","prompt":"left"},{"id":"right","agent":"right","prompt":"right"}],
 "edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},{"from":"left","to":"$end"},{"from":"right","to":"$end"}]}`)
	run := e.start("retry-cancelled", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	m := e.task("left")
	if _, err := e.msgs.Fail(e.ctx, e.agents["left"], m.ID, "broken", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "left"); err != nil {
		t.Fatal(err)
	}
	e.reply("left", e.task("left"), "fixed", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || !strings.Contains(got.Error, "right") {
		t.Fatalf("cancelled sibling vanished: %+v", got)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "right"); err != nil {
		t.Fatal(err)
	}
	e.reply("right", e.task("right"), "completed", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("all branches repaired: %+v", got)
	}
}

func TestWorkflowRetryLegacyExplicitFailureSurvivesFalseSuccess(t *testing.T) {
	e := newWF(t, "splitter", "gate", "notes")
	e.apply(`{"name":"legacy-explicit-fail","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"gate","agent":"gate","prompt":"gate"},{"id":"notes","agent":"notes","prompt":"notes"}],
 "edges":[{"from":"split","to":"gate"},{"from":"split","to":"notes"},
 {"from":"gate","to":"$fail","when":"!output.ok"},{"from":"gate","to":"$end","when":"output.ok"},{"from":"notes","to":"$end"}]}`)
	run := e.start("legacy-explicit-fail", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	e.reply("gate", e.task("gate"), "rejected", map[string]any{"ok": false})
	// Model the pre-fix engine: it subsequently retried only notes and reported
	// false success, while the immutable gate result still rejects the run.
	r := e.run(run.ID).Run
	r.State.StatusTracked = false
	r.State.Blocked = nil
	if err := e.repo.SaveRun(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "notes"); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "notes done", nil)
	r = e.run(run.ID).Run
	r.Status = domain.FlowSucceeded
	r.Error = ""
	r.State.StatusTracked = false
	r.State.Blocked = nil
	if err := e.repo.SaveRun(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "notes"); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "notes done again", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || !strings.Contains(got.Error, "gate") {
		t.Fatalf("legacy terminal edge erased: %+v", got)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "gate"); err != nil {
		t.Fatal(err)
	}
	e.reply("gate", e.task("gate"), "approved", map[string]any{"ok": true})
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("legacy gate repair: %+v", got)
	}
}

func TestWorkflowBranchRetryWithUntakenBackEdgeKeepsRequiredFailure(t *testing.T) {
	e := newWF(t, "splitter", "verifier", "notes")
	e.apply(`{"name":"retry-backedge","steps":[
 {"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"verify","agent":"verifier","prompt":"verify"},{"id":"notes","agent":"notes","prompt":"notes"}],
 "edges":[{"from":"split","to":"verify"},{"from":"split","to":"notes"},
 {"from":"verify","to":"$end"},{"from":"notes","to":"split","when":"output.again","maxIterations":1,"else":"$end"},
 {"from":"notes","to":"$end","when":"!output.again"}]}`)
	run := e.start("retry-backedge", nil)
	e.reply("splitter", e.task("splitter"), "split", nil)
	m := e.task("verifier")
	if _, err := e.msgs.Fail(e.ctx, e.agents["verifier"], m.ID, "required verification failed", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "notes"); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "notes done without restarting main path", map[string]any{"again": false})
	if got := e.run(run.ID).Run; got.Status != domain.FlowFailed || !strings.Contains(got.Error, "verify") {
		t.Fatalf("untaken back edge erased main failure: %+v", got)
	}
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "verify"); err != nil {
		t.Fatal(err)
	}
	e.reply("verifier", e.task("verifier"), "verified", nil)
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("main path repaired: %+v", got)
	}
}

func TestWorkflowBranchRetryActualAncestorReentryReselectsPath(t *testing.T) {
	e := newWF(t, "splitter", "verifier", "notes")
	e.apply(`{"name":"retry-actual-backedge","steps":[
 {"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},
 {"id":"verify","agent":"verifier","prompt":"verify"},{"id":"notes","agent":"notes","prompt":"notes"}],
 "edges":[{"from":"split","to":"verify","when":"output.verify"},{"from":"split","to":"notes"},
 {"from":"verify","to":"$end"},{"from":"notes","to":"split","when":"output.again","maxIterations":1,"else":"$end"},
 {"from":"notes","to":"$end","when":"!output.again"}]}`)
	run := e.start("retry-actual-backedge", nil)
	e.reply("splitter", e.task("splitter"), "split", map[string]any{"verify": true})
	m := e.task("verifier")
	if _, err := e.msgs.Fail(e.ctx, e.agents["verifier"], m.ID, "verification failed", false); err != nil {
		t.Fatal(err)
	}
	e.svc.Tick(e.ctx)
	if _, err := e.svc.Retry(e.ctx, e.alice, run.ID, "notes"); err != nil {
		t.Fatal(err)
	}
	e.reply("notes", e.task("notes"), "restart entry", map[string]any{"again": true})
	e.reply("splitter", e.task("splitter"), "new path does not select verify", map[string]any{"verify": false})
	e.reply("notes", e.task("notes"), "done", map[string]any{"again": false})
	if got := e.run(run.ID).Run; got.Status != domain.FlowSucceeded {
		t.Fatalf("actual entry restart could not reselect path: %+v", got)
	}
}
