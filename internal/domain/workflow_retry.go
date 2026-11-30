package domain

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
	for id := range s.Blocked {
		if scope[id] {
			delete(s.Blocked, id)
		}
	}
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
		} else {
			s.Joins[to] = keep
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
