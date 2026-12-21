package app_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type workflowCheckpointFault struct {
	domain.WorkflowRepository
	fail func(*domain.WorkflowRun, []*domain.RunStep) bool
}

func (r *workflowCheckpointFault) SaveProgress(ctx context.Context, run *domain.WorkflowRun, steps []*domain.RunStep) error {
	if r.fail(run, steps) {
		return errors.New("fixture: checkpoint unavailable")
	}
	return r.WorkflowRepository.SaveProgress(ctx, run, steps)
}

func (e *wfEnv) faultCheckpoint(fail func(*domain.WorkflowRun, []*domain.RunStep) bool) {
	e.svc = app.NewWorkflowService(&workflowCheckpointFault{e.repo, fail}, e.msgs, e.mr, security.IDs{}, e.clock, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func (e *wfEnv) restart(path string) *wfEnv {
	e.t.Helper()
	if err := e.db.Close(); err != nil {
		e.t.Fatal(err)
	}
	next := newWFAt(e.t, path)
	next.agents = e.agents
	next.clock.t = e.clock.t
	return next
}

func (e *wfEnv) taskCount(run string) int {
	e.t.Helper()
	ms, err := e.mr.ListRecent(e.ctx, "", 1000)
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, m := range ms {
		if m.Type == domain.TypeTask && m.Workflow == run {
			n++
		}
	}
	return n
}

const recoverOne = `{"name":"recover","steps":[{"id":"work","agent":"worker","prompt":"work"}],"edges":[{"from":"work","to":"$end"}]}`

func TestWorkflowRecoveryBeforeFirstCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path, "worker")
	e.apply(recoverOne)
	e.faultCheckpoint(func(*domain.WorkflowRun, []*domain.RunStep) bool { return true })
	if _, _, err := e.svc.Start(e.ctx, e.alice, "recover", app.StartInput{}); err == nil {
		t.Fatal("checkpoint fault was not returned")
	}
	runs, _ := e.repo.ListRuns(e.ctx, domain.RunFilter{})
	if len(runs) != 1 || e.taskCount(runs[0].ID) != 0 {
		t.Fatal("task escaped before its checkpoint")
	}
	e = e.restart(path)
	e.svc.Tick(e.ctx)
	e.svc.Tick(e.ctx)
	if e.taskCount(runs[0].ID) != 1 {
		t.Fatal("empty run was lost or started twice")
	}
	e.reply("worker", e.task("worker"), "done", nil)
	if e.run(runs[0].ID).Run.Status != domain.FlowSucceeded {
		t.Fatal("recovered run did not complete")
	}
}

func TestWorkflowRecoveryAfterTaskCreationBeforeCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path, "worker")
	e.apply(recoverOne)
	e.faultCheckpoint(func(r *domain.WorkflowRun, steps []*domain.RunStep) bool {
		return len(r.State.Pending) == 0 && len(steps) > 0 && steps[0].MessageID != ""
	})
	if _, _, err := e.svc.Start(e.ctx, e.alice, "recover", app.StartInput{}); err == nil {
		t.Fatal("lost checkpoint was not returned")
	}
	runs, _ := e.repo.ListRuns(e.ctx, domain.RunFilter{})
	id := runs[0].ID
	before := e.run(id)
	if e.taskCount(id) != 1 || len(before.Run.State.Pending) != 1 || before.Steps[0].MessageID != "" {
		t.Fatal("fixture did not stop in the uncertain dispatch window")
	}
	key, sender := before.Run.State.Pending[0].Key, before.Run.State.Pending[0].From
	created, err := e.mr.FindByIdempotencyKey(e.ctx, sender, key)
	if err != nil {
		t.Fatal(err)
	}
	e = e.restart(path)
	e.msgs.SetMemberNames(func(context.Context, string) string { return "renamed-member" })
	e.svc.Tick(e.ctx)
	e.svc.Tick(e.ctx)
	after := e.run(id)
	if e.taskCount(id) != 1 || len(after.Steps) != 1 || after.Steps[0].MessageID != created.ID || len(after.Run.State.Pending) != 0 {
		t.Fatal("uncertain creation was replayed as a new task")
	}
}

func TestWorkflowRecoveryAtomicFanout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path, "splitter", "left", "right")
	e.apply(`{"name":"fanout","steps":[{"id":"split","agent":"splitter","prompt":"split","dispatch":"all"},{"id":"left","agent":"left","prompt":"left"},{"id":"right","agent":"right","prompt":"right"}],"edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},{"from":"left","to":"$end"},{"from":"right","to":"$end"}]}`)
	run := e.start("fanout", nil)
	parent := e.task("splitter")
	// A real transaction failure after writing steps must roll them all back.
	if _, err := e.db.Exec(`CREATE TRIGGER fail_checkpoint BEFORE UPDATE ON workflow_runs BEGIN SELECT RAISE(FAIL, 'checkpoint unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	e.reply("splitter", parent, "done", nil)
	if len(e.run(run.ID).Steps) != 1 || e.taskCount(run.ID) != 1 {
		t.Fatal("partial graph checkpoint escaped")
	}
	if _, err := e.db.Exec(`DROP TRIGGER fail_checkpoint`); err != nil {
		t.Fatal(err)
	}
	// Then lose the acknowledgement of the first child dispatch. Recovery
	// must reuse that child and still dispatch the other fan-out branch.
	e.faultCheckpoint(func(r *domain.WorkflowRun, steps []*domain.RunStep) bool { return len(r.State.Pending) == 1 })
	e.svc.Tick(e.ctx)
	if len(e.run(run.ID).Steps) != 3 || e.taskCount(run.ID) != 2 {
		t.Fatal("fixture missed the fan-out dispatch window")
	}
	e = e.restart(path)
	e.svc.Tick(e.ctx)
	if e.taskCount(run.ID) != 3 || len(e.run(run.ID).Steps) != 3 {
		t.Fatal("fan-out lost a branch or duplicated completed work")
	}
	e.reply("left", e.task("left"), "left", nil)
	e.reply("right", e.task("right"), "right", nil)
	if e.run(run.ID).Run.Status != domain.FlowSucceeded {
		t.Fatal("recovered fan-out did not complete")
	}
}

type appliedMessageError struct {
	domain.MessageRepository
	failed bool
}

func (r *appliedMessageError) Create(ctx context.Context, m *domain.Message) error {
	if err := r.MessageRepository.Create(ctx, m); err != nil {
		return err
	}
	if !r.failed && m.Workflow != "" && m.Type == domain.TypeTask {
		r.failed = true
		return errors.New("fixture: insert applied but response lost")
	}
	return nil
}

func TestWorkflowRecoveryAfterMessageInsertUnknownResult(t *testing.T) {
	for _, mode := range []string{"resume", "cancel", "cancel-finished"} {
		t.Run(mode, func(t *testing.T) {
			cancel := mode != "resume"
			path := filepath.Join(t.TempDir(), "hub.db")
			e := newWFAt(t, path, "worker")
			e.apply(recoverOne)
			mr := &appliedMessageError{MessageRepository: e.mr}
			e.msgs = app.NewMessageService(sqlite.NewAgentRepo(e.db), mr, notify.NewMemory(), security.IDs{}, e.clock, app.DefaultMessagePolicy())
			e.svc = app.NewWorkflowService(e.repo, e.msgs, mr, security.IDs{}, e.clock, nil)
			if _, _, err := e.svc.Start(e.ctx, e.alice, "recover", app.StartInput{}); err == nil {
				t.Fatal("unknown message result was not returned")
			}
			runs, _ := e.repo.ListRuns(e.ctx, domain.RunFilter{})
			id := runs[0].ID
			if e.taskCount(id) != 1 || len(e.run(id).Run.State.Pending) != 1 {
				t.Fatal("uncertain result was treated as a definitive failure")
			}
			if cancel {
				if mode == "cancel-finished" {
					m := e.task("worker")
					if _, err := e.msgs.Reply(e.ctx, e.agents["worker"], m.ID, "done", false); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := e.svc.CancelStep(e.ctx, e.alice, id, "work"); err != nil {
					t.Fatal(err)
				}
			}
			e = e.restart(path)
			e.svc.Tick(e.ctx)
			if e.taskCount(id) != 1 || len(e.run(id).Run.State.Pending) != 0 {
				t.Fatal("applied message was duplicated")
			}
			if cancel {
				st := e.run(id).Steps[0]
				m, err := e.mr.Get(e.ctx, st.MessageID)
				if err != nil || !m.Status.Terminal() || st.Status != domain.StepCancelled {
					t.Fatalf("cancelled unknown send left an orphan task: %+v %v", m, err)
				}
			}
		})
	}
}

func TestWorkflowRecoveryOfTerminalPendingStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	e := newWFAt(t, path, "worker")
	e.apply(recoverOne)
	run := e.start("recover", nil)
	task := e.task("worker")
	e.faultCheckpoint(func(r *domain.WorkflowRun, steps []*domain.RunStep) bool { return len(r.State.Pending) == 0 })
	if _, err := e.svc.CancelStep(e.ctx, e.alice, run.ID, "work"); err == nil {
		t.Fatal("stop checkpoint failure was not returned")
	}
	e = e.restart(path)
	e.svc.Tick(e.ctx)
	m, err := e.mr.Get(e.ctx, task.ID)
	if err != nil || !m.Status.Terminal() || len(e.run(run.ID).Run.State.Pending) != 0 || e.taskCount(run.ID) != 1 {
		t.Fatalf("terminal stop was lost/replayed: %+v %v", m, err)
	}
	if st := e.run(run.ID).Steps[0]; st.CancelReason != domain.StepCancelManual {
		t.Fatal("manual stop lost its provenance")
	}
}
