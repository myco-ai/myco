package cli

import (
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

// The runner widens spawn.dirs only for the owner this computer accepted.
func TestAcceptedOwner(t *testing.T) {
	id := func(s string) *string { return &s }
	for _, tc := range []struct {
		name   string
		me     *api.Agent
		pinned string
		want   string
		ok     bool
	}{
		{"first confirmed owner is remembered", &api.Agent{MachineOwnerID: id("alice")}, "", "alice", true},
		{"same owner", &api.Agent{MachineOwnerID: id("alice")}, "alice", "alice", true},
		{"transferred on the hub, unconfirmed", &api.Agent{MachineOwnerID: id("mallory"), MachineOwnerUnconfirmed: true}, "alice", "alice", false},
		{"unconfirmed and nothing pinned yet", &api.Agent{MachineOwnerID: id("mallory"), MachineOwnerUnconfirmed: true}, "", "", false},
		{"hub says confirmed but names someone else", &api.Agent{MachineOwnerID: id("mallory")}, "alice", "alice", false},
		{"unowned, hub owner acts", &api.Agent{MachineOwnerID: id("")}, "", "", true},
		{"older hub, nothing pinned", &api.Agent{}, "", "", true},
		{"older hub, owner pinned", &api.Agent{}, "alice", "alice", false},
		{"no answer", nil, "alice", "alice", false},
	} {
		got, ok := acceptedOwner(tc.me, tc.pinned)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %q %v, want %q %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
