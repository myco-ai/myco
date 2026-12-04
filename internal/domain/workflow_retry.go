package domain

import "slices"

// RetryScope contains the nodes owned by this branch: they cannot be reached
// from the entry without passing through from (graph dominators). Mere
// reachability is insufficient: a conditional back edge must not let a side
// branch discard an independent main-path failure.
func (d *WorkflowDef) RetryScope(from string) map[string]bool {
	reachable := func(start, omit string) map[string]bool {
		seen := map[string]bool{}
		pending := []string{start}
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if id == omit || seen[id] || d.Step(id) == nil {
				continue
			}
			seen[id] = true
			for _, edge := range d.Out(id) {
				pending = append(pending, edge.Edge.To, edge.Edge.Else)
			}
		}
		return seen
	}
	scope := reachable(from, "")
	for id := range reachable(d.EntryStep(), from) {
		delete(scope, id)
	}
	return scope
}

// PrepareRetry invalidates only the retried walk. In particular, keep arrivals
// from other branches at joins and terminal failures outside this retry's scope.
func (s *RunState) PrepareRetry(d *WorkflowDef, from string) {
	scope := d.RetryScope(from)
	s.clearRetryBlocks(scope, nil, true, "")
	for to, arrived := range s.Joins {
		keep := arrived[:0]
		for _, id := range arrived {
			if !scope[id] {
				keep = append(keep, id)
			}
		}
		if len(keep) == 0 {
			delete(s.Joins, to)
			delete(s.JoinIn, to)
			delete(s.JoinParents, to)
		} else {
			s.Joins[to] = keep
		}
	}
	for _, parents := range s.JoinParents {
		for id := range parents {
			if scope[id] {
				delete(parents, id)
			}
		}
	}
	for _, inputs := range s.JoinIn {
		for id := range inputs {
			if scope[id] {
				delete(inputs, id)
			}
		}
	}
}

// RecordBlock appends a causal fact without overwriting independent failures.
func (s *RunState) RecordBlock(id, reason string, path []WorkflowStepAttempt) {
	s.StatusTracked = true
	if s.Blocked == nil {
		s.Blocked = map[string]string{}
	}
	if s.BlockCauses == nil {
		s.BlockCauses = map[string][]WorkflowBlockCause{}
	}
	previous, exists := s.Blocked[id]
	facts := s.BlockCauses[id]
	if !exists {
		facts = nil
	} else if len(facts) == 0 {
		facts = append(facts, WorkflowBlockCause{Reason: previous})
	}
	for _, fact := range facts {
		if fact.Reason == reason && slices.Equal(fact.Path, path) {
			s.Blocked[id] = reason
			return
		}
	}
	s.BlockCauses[id] = append(facts, WorkflowBlockCause{Reason: reason, Path: slices.Clone(path)})
	s.Blocked[id] = reason
}

// ClearActivationBlocks retains facts from other branches of a shared handler.
// Re-entering an ancestor still replaces that ancestor's walk, as before.
func (s *RunState) ClearActivationBlocks(d *WorkflowDef, id string, parents []WorkflowStepAttempt) {
	if len(s.Blocked) == 0 {
		return
	}
	owned := d.RetryScope(id)
	if len(parents) == 0 {
		s.clearRetryBlocks(owned, nil, true, "")
		return
	}
	causes := map[string]bool{}
	for _, parent := range parents {
		if owned[parent.Step] {
			s.clearRetryBlocks(owned, nil, true, "")
			return
		}
		for step := range d.RetryScope(parent.Step) {
			causes[step] = true
		}
	}
	s.clearRetryBlocks(causes, owned, false, id)
}

// A retry may replace an owned node outright, or invalidate a recorded cause
// at a shared node. Unknown facts survive unless the node itself is retried.
func (s *RunState) clearRetryBlocks(scope, limit map[string]bool, owned bool, restarting string) {
	for id := range s.Blocked {
		if limit != nil && !limit[id] {
			continue
		}
		if owned && scope[id] {
			delete(s.Blocked, id)
			delete(s.BlockCauses, id)
			continue
		}
		facts := s.BlockCauses[id]
		if len(facts) == 0 {
			continue
		}
		keep := facts[:0]
		for _, fact := range facts {
			// A direct failure/cancellation of this node is superseded when
			// the new walk actually executes it; routed failures keep origins.
			replaced := id == restarting && len(fact.Path) == 1 && fact.Path[0].Step == id
			for _, cause := range fact.Path {
				if scope[cause.Step] {
					replaced = true
					break
				}
			}
			if !replaced {
				keep = append(keep, fact)
			}
		}
		if len(keep) == 0 {
			delete(s.Blocked, id)
			delete(s.BlockCauses, id)
		} else {
			s.BlockCauses[id] = keep
			s.Blocked[id] = keep[len(keep)-1].Reason
		}
	}
}
