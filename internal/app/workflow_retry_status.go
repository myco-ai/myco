package app

import (
	"fmt"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
)

func (f *flow) block(id, why string) {
	f.run.State.StatusTracked = true
	if f.run.State.Blocked == nil {
		f.run.State.Blocked = map[string]string{}
	}
	f.run.State.Blocked[id] = why
}

func (f *flow) failAt(id, why string) {
	f.block(id, why)
	f.end(domain.FlowFailed, why)
}

// Older run snapshots did not persist blocking facts. Recover unresolved work
// before clearing their terminal status. The latest instance wins; earlier
// failures handled by a subsequent attempt are historical, not blockers.
func (f *flow) restoreRetryStatus() error {
	if f.run.State.StatusTracked {
		return nil
	}
	// Replay only engine-authored terminal/retry events for legacy snapshots.
	// A historical false-success event must not erase an earlier blocking edge.
	events, err := f.s.repo.Events(f.ctx, f.run.ID)
	if err != nil {
		return err
	}
	superseded := map[string]bool{}
	lastStep := ""
	for _, ev := range events {
		if ev.Kind == domain.EvRetry && strings.HasSuffix(ev.Text, " 从这一步重新开始") {
			for id := range f.def.RetryScope(ev.Step) {
				delete(f.run.State.Blocked, id)
				superseded[id] = true
			}
			lastStep = ""
			continue
		}
		if ev.Step != "" {
			if ev.Kind == domain.EvStep {
				for owned := range f.def.RetryScope(ev.Step) {
					delete(f.run.State.Blocked, owned)
					superseded[owned] = true
				}
			}
			lastStep = ev.Step
			switch ev.Kind {
			case domain.EvStep, domain.EvFailed, domain.EvDone, domain.EvDecided:
				delete(superseded, ev.Step)
				delete(f.run.State.Blocked, ev.Step)
			}
		}
		if ev.Kind == domain.EvFinished && strings.HasPrefix(ev.Text, "失败了：") {
			why := strings.TrimPrefix(ev.Text, "失败了：")
			source := lastStep
			for _, def := range f.def.Steps {
				if strings.HasPrefix(why, def.ID+" 等不齐：") {
					source = def.ID
					break
				}
			}
			if source != "" {
				f.block(source, why)
			}
		}
	}
	latest := map[string]*domain.RunStep{}
	for _, st := range f.steps {
		latest[st.StepID] = st
	}
	for _, def := range f.def.Steps {
		st := latest[def.ID]
		if st == nil || superseded[def.ID] {
			continue
		}
		if st.Status == domain.StepCancelled {
			f.block(def.ID, fmt.Sprintf("步骤 %s 尚未完成", def.Label()))
		}
		if st.Status == domain.StepFailed {
			handled := false
			for _, edge := range f.def.Out(def.ID) {
				if edge.Edge.OnError {
					handled = true
					break
				}
			}
			if !handled {
				f.block(def.ID, fmt.Sprintf("步骤 %s 失败了：%s", def.Label(), st.Error))
			}
		}
	}
	f.run.State.StatusTracked = true
	return nil
}
