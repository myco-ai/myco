package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// WorkflowRetryOptions keeps the default branch-only retry explicit.
type WorkflowRetryOptions struct {
	ResumeCancelled bool
}

// WorkflowRetryReport describes this retry, not a persistent property of the run.
type WorkflowRetryReport struct {
	Resumed        []string
	SkippedUnknown []string
	SkippedManual  []string
}

// RetryWithOptions optionally restores siblings interrupted by the engine ending
// the run. The latest attempt and recorded provenance are authoritative; legacy
// error strings are never used to infer permission to resume work.
func (s *WorkflowService) RetryWithOptions(ctx context.Context, c Caller, id, from string, opts WorkflowRetryOptions) (*domain.WorkflowRun, *WorkflowRetryReport, error) {
	return s.retry(ctx, c, id, from, opts, false)
}

func (s *WorkflowService) retry(ctx context.Context, c Caller, id, from string, opts WorkflowRetryOptions, stepOnly bool) (*domain.WorkflowRun, *WorkflowRetryReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(ctx, c, id)
	if err != nil {
		return nil, nil, err
	}
	if stepOnly {
		st, err := f.currentStep(from)
		if err != nil {
			return nil, nil, err
		}
		if st.Status != domain.StepFailed && st.Status != domain.StepCancelled {
			return nil, nil, domain.Errf(domain.CodeInvalidState, "step %s is not failed or cancelled", from)
		}
		from = st.StepID
		scope := f.def.RetryScope(from)
		for _, other := range f.steps {
			if !domain.StepOver(other.Status) && scope[other.StepID] {
				return nil, nil, domain.Errf(domain.CodeInvalidState, "step %s still has active work in its retry branch", from)
			}
		}
	} else if !domain.FlowOver(f.run.Status) {
		return nil, nil, domain.Errf(domain.CodeInvalidState, "run %s is still going", id).WithSuggestion("cancel it first, or wait for it to end")
	}
	if from == "" {
		// Prefer the actual failure over a sibling cancelled by the run ending.
		for _, status := range []string{domain.StepFailed, domain.StepCancelled} {
			for i := len(f.steps) - 1; i >= 0; i-- {
				if st := f.steps[i]; st.Status == status {
					latest, _ := f.currentStep(st.StepID)
					if latest == st {
						from = st.StepID
						break
					}
				}
			}
			if from != "" {
				break
			}
		}
	}
	if from == "" {
		return nil, nil, domain.Errf(domain.CodeInvalidArgument, "no step failed in run %s", id).WithSuggestion("name the step to start from: --from <step>")
	}
	if f.def.Step(from) == nil {
		return nil, nil, domain.Errf(domain.CodeNotFound, "the workflow has no step %s", from)
	}
	if err := f.restoreRetryStatus(); err != nil {
		return nil, nil, err
	}
	report := &WorkflowRetryReport{Resumed: []string{}, SkippedUnknown: []string{}, SkippedManual: []string{}}
	var resume []*domain.RunStep
	if opts.ResumeCancelled {
		scope := f.def.RetryScope(from)
		latest := map[string]*domain.RunStep{}
		for _, st := range f.steps {
			// Persisted rows are ordered by wall time, which can move back.
			// The engine's monotonic attempt number defines "latest".
			if previous := latest[st.StepID]; previous == nil || st.Attempt >= previous.Attempt {
				latest[st.StepID] = st
			}
		}
		// Definition order makes both the dispatch and the result deterministic.
		for _, def := range f.def.Steps {
			st := latest[def.ID]
			if scope[def.ID] || st == nil || st.Status != domain.StepCancelled {
				continue
			}
			switch st.CancelReason {
			case domain.StepCancelRunEnded:
				resume = append(resume, st)
			case domain.StepCancelManual:
				report.SkippedManual = append(report.SkippedManual, st.StepID)
			default:
				report.SkippedUnknown = append(report.SkippedUnknown, st.StepID)
			}
		}
	}
	// Check only work this request restarts, before changing the run or sending
	// anything. Resumed siblings retain their frozen recipient, including roles
	// and templates that may now resolve differently.
	if f.run.Project != "" {
		var targets []domain.StepDef
		def := f.def.Step(from)
		if def.Kind() != domain.StepHuman {
			_, target, err := f.compose(def, f.count(from)+1, f.inputOf(from))
			if err != nil {
				return nil, nil, err
			}
			targets = append(targets, domain.StepDef{ID: from, Agent: target})
		}
		for _, st := range resume {
			if st.Kind != domain.StepHuman {
				targets = append(targets, domain.StepDef{ID: st.StepID, Agent: st.Target})
			}
		}
		if err := s.checkProjectSteps(ctx, f.run.Project, targets); err != nil {
			return nil, nil, err
		}
	}
	f.run.State.PrepareRetry(f.def, from)
	f.run.Status, f.run.Error, f.run.EndedAt = domain.FlowRunning, "", time.Time{}
	f.event(domain.EvRetry, from, c.who()+" 从这一步重新开始")
	// Start the explicitly requested branch as before. Do not replay successors
	// of a sibling until that sibling produces its new result.
	f.activate(from, f.inputOf(from))
	for _, st := range resume {
		if domain.FlowOver(f.run.Status) {
			break
		}
		// Keep blockers for siblings we cannot start if the requested branch
		// has already ended this retry (for example a dispatch failure).
		f.run.State.PrepareRetry(f.def, st.StepID)
		before := len(f.steps)
		f.activateAttempt(st.StepID, st.Payload, st)
		if len(f.steps) > before {
			report.Resumed = append(report.Resumed, st.StepID)
		}
	}
	f.settle()
	err = f.save()
	// A sibling queued after a failed dispatch was never actually resumed.
	report.Resumed = slices.DeleteFunc(report.Resumed, func(id string) bool {
		st, _ := f.currentStep(id)
		return st == nil || (st.Kind != domain.StepHuman && st.MessageID == "")
	})
	if err == nil && opts.ResumeCancelled {
		f.event(domain.EvRetry, "", "恢复因运行结束取消的步骤："+strings.Join(report.Resumed, ", "))
		if len(report.SkippedUnknown) > 0 {
			f.event(domain.EvRetry, "", "未恢复（没有已知取消原因）："+strings.Join(report.SkippedUnknown, ", "))
		}
		if len(report.SkippedManual) > 0 {
			f.event(domain.EvRetry, "", "未恢复（人工取消）："+strings.Join(report.SkippedManual, ", "))
		}
	}
	return f.run, report, err
}
