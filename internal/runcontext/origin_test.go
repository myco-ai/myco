package runcontext

import (
	"errors"
	"testing"
)

func TestOriginRejectsParentPIDReuseAndReparenting(t *testing.T) {
	root := processOrigin{ProcessIdentity: ProcessIdentity{PID: 10, Born: 1}, Parent: 1}
	caller := processOrigin{ProcessIdentity: ProcessIdentity{PID: 30, Born: 200}, Parent: 20}
	// The old parent is gone by the time it is inspected; PID 20 now belongs
	// to a fresh process. The caller's kernel PPID has already become 1.
	reused := processOrigin{ProcessIdentity: ProcessIdentity{PID: 20, Born: 200}, Parent: 10}
	r := record{Root: root.ProcessIdentity, Fence: 100}
	reads := 0
	inspect := func(pid int) (processOrigin, error) {
		switch pid {
		case 10:
			return root, nil
		case 20:
			return reused, nil
		case 30:
			reads++
			p := caller
			if reads > 1 {
				p.Parent = 1
			}
			return p, nil
		}
		return processOrigin{}, errors.New("missing")
	}
	if checkOriginWith(r, 30, inspect) == nil {
		t.Fatal("reparented caller adopted a reused parent PID")
	}
}
