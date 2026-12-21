package app

import (
	"slices"

	"github.com/myco-ai/myco/internal/domain"
)

// dispatch applies one already-committed intent. save commits its outcome before
// dispatching the next one. Unknown storage failures keep the same intent/key;
// a recovery must not invent a fresh task or a new graph activation.
func (f *flow) dispatch() error {
	p := f.run.State.Pending[0]
	var st *domain.RunStep
	for _, x := range f.steps {
		if x.ID == p.StepRunID {
			st = x
			break
		}
	}
	remove := func() { f.run.State.Pending = f.run.State.Pending[1:] }
	if st == nil {
		return domain.Errf(domain.CodeInternal, "workflow dispatch %s has no step %s", p.Key, p.StepRunID)
	}
	if p.TaskID != "" {
		m, err := f.s.msgRepo.Get(f.ctx, p.TaskID)
		if err != nil {
			if domain.IsCode(err, domain.CodeNotFound) {
				remove() // a removed task has no live execution to stop
				return nil
			}
			return err
		}
		reason := ""
		if m.Status.Terminal() {
			if m.Error == domain.StoppedBySender {
				// A previous unconfirmed stop and a concurrent manual stop are
				// indistinguishable: never auto-resume that cancellation.
				reason = domain.StepCancelManual
			}
		} else {
			if _, err := f.s.messages.StopFromConsole(f.ctx, f.run.Owner, true, p.TaskID, func(domain.AgentName) error { return nil }); err != nil {
				return err
			}
			reason = domain.StepCancelRunEnded
		}
		if st.Status == domain.StepCancelled && st.CancelReason != domain.StepCancelManual {
			st.CancelReason = reason
			f.touch(st)
		}
		remove()
		return nil
	}
	if st.Status != domain.StepRunning || domain.FlowOver(f.run.Status) {
		// A previous send may have applied even though its acknowledgement
		// never reached the checkpoint. Resolve its key before discarding a
		// cancelled intent, or its real task would be left running orphaned.
		m, err := f.s.msgRepo.FindByIdempotencyKey(f.ctx, p.From, p.Key)
		if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
			return err
		}
		if m != nil {
			st.MessageID = m.ID
			if !slices.Contains(st.Tasks, m.ID) {
				st.Tasks = append(st.Tasks, m.ID)
			}
			f.touch(st)
			if !m.Status.Terminal() {
				// Checkpoint the exact task to stop before touching it.
				f.run.State.Pending[0] = domain.WorkflowDispatch{Key: p.Key, StepRunID: p.StepRunID, TaskID: m.ID}
				return nil
			}
		}
		remove()
		return nil
	}
	// From was resolved before the checkpoint. Using the frozen sender also
	// preserves the message uniqueness scope if the member has since renamed.
	out, err := f.s.messages.send(f.ctx, &domain.Agent{Name: p.From, Owner: f.run.OwnerID}, SendInput{
		To: p.To, Type: string(domain.TypeTask), Body: p.Body, ThreadID: p.Thread,
		Project: f.projectFor(p.Thread), Workflow: f.run.ID, IdempotencyKey: p.Key,
	}, true)
	if err != nil {
		if !dispatchRejected(err) {
			return err
		}
		remove()
		f.failed(st, "发不出去："+errText(err))
		f.settle()
		return nil
	}
	st.MessageID = out.Message.ID
	st.Tasks = append(st.Tasks, out.Message.ID)
	if p.Event != "" {
		f.event(domain.EvStep, st.StepID, p.Event)
	}
	f.touch(st)
	remove()
	return nil
}

// Policy/validation rejections definitively created no task. An internal or
// context error may follow a successful insert; keep its intent for recovery.
func dispatchRejected(err error) bool {
	for _, code := range []domain.ErrorCode{domain.CodeInvalidArgument, domain.CodeNotFound, domain.CodePermissionDenied, domain.CodeUnauthenticated, domain.CodeUnsupported, domain.CodeE2ERequired} {
		if domain.IsCode(err, code) {
			return true
		}
	}
	return false
}
