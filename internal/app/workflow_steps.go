package app

import (
	"context"

	"github.com/myco-ai/myco/internal/domain"
)

// currentStep accepts a logical step ID or its latest immutable instance ID.
// Refusing older instances prevents a stale screen from stopping a new attempt.
func (f *flow) currentStep(ref string) (*domain.RunStep, error) {
	id := ref
	for _, st := range f.steps {
		if st.ID == ref {
			id = st.StepID
			break
		}
	}
	var latest *domain.RunStep
	for _, st := range f.steps {
		if st.StepID == id && (latest == nil || st.Attempt >= latest.Attempt) {
			latest = st
		}
	}
	if latest == nil {
		return nil, domain.Errf(domain.CodeNotFound, "run %s has no step %s", f.run.ID, ref)
	}
	if ref != id && latest.ID != ref {
		return nil, domain.Errf(domain.CodeInvalidState, "step %s has a newer attempt", ref)
	}
	return latest, nil
}

// CancelStep stops only this step. Siblings continue; successors remain blocked
// until an explicit retry supplies its result. No error edge is taken on a stop.
func (s *WorkflowService) CancelStep(ctx context.Context, c Caller, id, step string) (*domain.WorkflowRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(ctx, c, id)
	if err != nil {
		return nil, err
	}
	st, err := f.currentStep(step)
	if err != nil {
		return nil, err
	}
	if st.Status == domain.StepCancelled && st.CancelReason == domain.StepCancelManual {
		return f.run, f.save()
	}
	if domain.FlowOver(f.run.Status) || domain.StepOver(st.Status) {
		return nil, domain.Errf(domain.CodeInvalidState, "step %s is not active", step)
	}
	if st.Status == domain.StepRunning {
		f.stopTask(st)
	}
	st.Status, st.CancelReason, st.Error, st.EndedAt = domain.StepCancelled, domain.StepCancelManual, "这一步被单独停止了", f.now()
	f.run.State.RecordBlock(st.StepID, st.Error, []domain.WorkflowStepAttempt{stepAttempt(st)})
	f.touch(st)
	f.event(domain.EvCancelled, st.StepID, c.who()+" 停止了这一步")
	f.settle()
	return f.run, f.save()
}

// RetryStep retries a failed/cancelled step even while independent siblings run.
// Completed steps cannot be selected through this action.
func (s *WorkflowService) RetryStep(ctx context.Context, c Caller, id, step string) (*domain.WorkflowRun, error) {
	run, _, err := s.retry(ctx, c, id, step, WorkflowRetryOptions{}, true)
	return run, err
}
