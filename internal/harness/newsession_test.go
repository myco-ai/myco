package harness

import "testing"

func TestNewSessionMarker(t *testing.T) {
	first, second := NewSessionMarker(), NewSessionMarker()
	if first == second || !IsNewSession(first) || !IsNewSession(second) {
		t.Fatal("markers must be unique new sessions")
	}
	for _, bad := range []string{"", "session", "new:", "new:0123456789012345678901234567890x", "fork:source:01234567"} {
		if IsNewSession(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, fork := ForkSource(first); fork {
		t.Fatal("new session is not a fork")
	}
}
